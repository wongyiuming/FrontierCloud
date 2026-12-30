//go:build linux

package hostsecurity

import (
    "context"
    "encoding/json"
    "errors"
    "net"
    "net/netip"
    "os"
    "sync"
    "syscall"
    "time"

    "golang.org/x/sys/unix"
)

// LocalObservation is sent across the monitor's private Compose volume. It
// carries classified events only, never packet contents or credentials.
type LocalObservation struct {
    Protocol string `json:"protocol"`
    Source netip.Addr `json:"source"`
    Port uint16 `json:"port"`
}

type ObservationSocket struct {
    listener *net.UnixListener
    mu sync.Mutex
    consumer *net.UnixConn
}

func ListenObservations(path string) (*ObservationSocket,error) {
    // The socket lives in the root-owned status directory. Only the monitor
    // has a writable mount. Recover a stale socket after an unclean exit.
    if info,err:=os.Lstat(path); err==nil {
        if info.Mode()&os.ModeSocket==0 {return nil,errors.New("unexpected host observation socket path")}
        if err:=os.Remove(path);err!=nil{return nil,err}
    } else if !errors.Is(err,os.ErrNotExist){return nil,err}
    l,err:=net.ListenUnix("unixpacket",&net.UnixAddr{Name:path,Net:"unixpacket"})
    if err!=nil{return nil,err}
    if err=os.Chmod(path,0666);err!=nil {l.Close();return nil,err}
    return &ObservationSocket{listener:l},nil
}

func (s *ObservationSocket) Serve(ctx context.Context, webUID uint32) error {
    stop:=context.AfterFunc(ctx,func(){s.listener.Close()})
    defer stop()
    defer func(){
        s.mu.Lock()
        defer s.mu.Unlock()
        if s.consumer!=nil {s.consumer.Close();s.consumer=nil}
        s.listener.Close()
    }()
    for {
        conn,err:=s.listener.AcceptUnix()
        if err!=nil {if ctx.Err()!=nil{return ctx.Err()};return err}
        raw,err:=conn.SyscallConn()
        var cred *syscall.Ucred
        if err==nil {
            err=raw.Control(func(fd uintptr){cred,_=syscall.GetsockoptUcred(int(fd),syscall.SOL_SOCKET,syscall.SO_PEERCRED)})
        }
        if err!=nil || cred==nil || cred.Uid!=webUID {conn.Close();continue}
        s.mu.Lock()
        if s.consumer!=nil {s.consumer.Close()}
        s.consumer=conn
        s.mu.Unlock()
    }
}

func (s *ObservationSocket) Send(event LocalObservation) error {
    if (event.Protocol!="tcp" && event.Protocol!="udp") || !event.Source.IsValid() || event.Port==0 {return errors.New("invalid host observation")}
    data,err:=json.Marshal(event)
    if err!=nil{return err}
    s.mu.Lock()
    defer s.mu.Unlock()
    if s.consumer==nil{return errors.New("host observation consumer unavailable")}
    if err=s.consumer.SetWriteDeadline(time.Now().Add(250*time.Millisecond));err==nil {
        _,err=s.consumer.Write(data)
    }
    if err!=nil {s.consumer.Close();s.consumer=nil}
    return err
}

// Connected checks only the accepted, UID-verified socket. A quiet network
// must not require synthetic packets to notice that the consumer went away.
func (s *ObservationSocket) Connected() bool {
    s.mu.Lock()
    defer s.mu.Unlock()
    if s.consumer == nil {
        return false
    }
    raw, err := s.consumer.SyscallConn()
    if err != nil {
        return false
    }
    connected := false
    err = raw.Control(func(fd uintptr) {
        fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLRDHUP}}
        n, err := unix.Poll(fds, 0)
        connected = err == nil && n == 0
    })
    return err == nil && connected
}
