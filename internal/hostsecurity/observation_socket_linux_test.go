//go:build linux

package hostsecurity

import (
    "context"
    "encoding/json"
    "net"
    "net/netip"
    "os"
    "path/filepath"
    "testing"
    "time"
)

func TestObservationSocketDeliversClassifiedPacket(t *testing.T) {
    path:=filepath.Join(t.TempDir(),"events")
    s,err:=ListenObservations(path)
    if err!=nil {t.Fatal(err)}
    ctx,cancel:=context.WithCancel(context.Background())
    done:=make(chan error,1)
    go func(){done<-s.Serve(ctx,uint32(os.Getuid()))}()
    defer func(){cancel();<-done}()
    client,err:=net.Dial("unixpacket",path)
    if err!=nil {t.Fatal(err)}
    defer client.Close()
    event:=LocalObservation{"tcp",netip.MustParseAddr("192.0.2.7"),22}
    deadline:=time.Now().Add(2*time.Second)
    for s.Send(event)!=nil {
        if time.Now().After(deadline){t.Fatal("consumer did not connect")}
        time.Sleep(time.Millisecond)
    }
    if err=client.SetReadDeadline(deadline);err!=nil {t.Fatal(err)}
    buf:=make([]byte,512)
    n,err:=client.Read(buf)
    if err!=nil {t.Fatal(err)}
    var got LocalObservation
    if err=json.Unmarshal(buf[:n],&got);err!=nil || got!=event {t.Fatalf("unexpected observation %+v, %v",got,err)}
}

func TestObservationSocketTracksIdleConsumer(t *testing.T) {
    path := filepath.Join(t.TempDir(), "events")
    s, err := ListenObservations(path)
    if err != nil {t.Fatal(err)}
    ctx, cancel := context.WithCancel(context.Background())
    done := make(chan error, 1)
    go func(){done <- s.Serve(ctx, uint32(os.Getuid()))}()
    defer func(){cancel(); <-done}()
    if s.Connected() {t.Fatal("no web receiver")}
    for range 2 {
        conn,err := net.Dial("unixpacket", path)
        if err != nil {t.Fatal(err)}
        deadline := time.Now().Add(2*time.Second)
        for !s.Connected() && time.Now().Before(deadline) {time.Sleep(time.Millisecond)}
        if !s.Connected() {conn.Close();t.Fatal("receiver not recognized")}
        conn.Close()
        for s.Connected() && time.Now().Before(deadline) {time.Sleep(time.Millisecond)}
        if s.Connected() {t.Fatal("stale consumer")}
    }
}
