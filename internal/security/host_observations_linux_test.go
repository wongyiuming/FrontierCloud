//go:build linux

package security

import (
    "context"
    "net"
    "path/filepath"
    "strings"
    "testing"
    "time"

    "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
    storeSQLite "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
)

func TestHostPolicyMonitorReconnect(t *testing.T){
    dir:=t.TempDir()
    t.Setenv("HOST_SECURITY_STATUS_FILE",filepath.Join(dir,"status.json"))
    db,err:=storeSQLite.Open(filepath.Join(dir,"test.sqlite"))
    if err!=nil{t.Fatal(err)}
    defer db.Close()
    ctx,cancel:=context.WithTimeout(context.Background(),8*time.Second)
    defer cancel()
    if err=db.Initialize(ctx);err!=nil{t.Fatal(err)}
    svc,err:=New(config.Config{DataRoot:dir,SecurityInvalidWindow:3600},db.Security())
    if err!=nil{t.Fatal(err)}
    defer svc.Close()
    path:=filepath.Join(dir,"events.sock")
    listen:=func()*net.UnixListener{
        l,e:=net.ListenUnix("unixpacket",&net.UnixAddr{Name:path,Net:"unixpacket"})
        if e!=nil{t.Fatal(e)}
        deadline,_:=ctx.Deadline()
        l.SetDeadline(deadline)
        return l
    }
    l:=listen()
    done:=make(chan struct{})
    go func(){defer close(done);svc.RunHostObservations(ctx,strings.Repeat("a",32))}()
    defer func(){cancel();<-done}()
    const ip="192.0.2.7"
    for attempt:=1;attempt<=2;attempt++{
        c,e:=l.AcceptUnix()
        if e!=nil{t.Fatal(e)}
        ban,e:=svc.Block(ctx,ip)
        if e!=nil || ban!=nil {t.Fatal("ban before second packet",ban,e)}
        _,e=c.Write([]byte(`{"source":"192.0.2.7","port":22,"protocol":"tcp"}`))
        c.Close()
        l.Close()
        if e!=nil{t.Fatal(e)}
        if attempt==1{l=listen()}
    }
    for {
        ban,e:=svc.Block(ctx,ip)
        if e!=nil {t.Fatal(e)}
        if ban!=nil {break}
        select{case <-ctx.Done():t.Fatal(ctx.Err());case <-time.After(10*time.Millisecond):}
    }
}
