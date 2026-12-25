package security

import (
    "context"
    "encoding/json"
    "errors"
    "log/slog"
    "net"
    "net/netip"
    "path/filepath"
    "time"

    "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// RunHostObservations connects only to the monitor's read-only volume. A
// disconnected producer is retried, but individual packets are never replayed.
func (s *Service) RunHostObservations(ctx context.Context, nodeID string) {
    RunHostObservationReceiver(ctx,s.selfStatusPath,func(ctx context.Context, protocol string, source netip.Addr, port uint16) error {
        if protocol=="udp" {return s.RecordUDPObservation(ctx,source,port,nodeID)}
        _,err:=s.InvalidPort(ctx,source.String(),port,store.AdminAudit{SourceSummary:"host-monitor"})
        return err
    })
}

type observationSink func(context.Context,string,netip.Addr,uint16) error

func RunHostObservationReceiver(ctx context.Context,statusPath string,record observationSink) {
    if statusPath=="" {return}
    path:=filepath.Join(filepath.Dir(statusPath),"events.sock")
    dialer:=net.Dialer{}
    down:=false
    for ctx.Err()==nil {
        conn,err:=dialer.DialContext(ctx,"unixpacket",path)
        if err==nil {
            if down {slog.Info("Host observation monitor reconnected");down=false}
            stop:=context.AfterFunc(ctx,func(){conn.Close()})
            err=receiveHostObservations(ctx,conn,record)
            stop()
            conn.Close()
        }
        if ctx.Err()!=nil{return}
        if err!=nil && !down {slog.Warn("Host observation receiver disconnected");down=true}
        select {case <-ctx.Done():return;case <-time.After(time.Second):}
    }
}

func receiveHostObservations(ctx context.Context, conn net.Conn,record observationSink) error {
    var packet [513]byte
    for {
        n,err:=conn.Read(packet[:])
        if err!=nil{return err}
        var event struct{
            Source netip.Addr
            Protocol string
            Port uint16
        }
        if n>512 || json.Unmarshal(packet[:n],&event)!=nil || !event.Source.Unmap().IsGlobalUnicast() || event.Source.Zone()!="" || event.Port==0 {
            return errors.New("invalid host observation")
        }
        if event.Protocol!="tcp" && event.Protocol!="udp" {return errors.New("unknown host observation protocol")}
        write,cancel:=context.WithTimeout(ctx,4*time.Second)
        err=record(write,event.Protocol,event.Source.Unmap(),event.Port)
        cancel()
        if err!=nil{return err}
    }
}
