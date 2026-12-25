//go:build linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
 "sync/atomic"
 "errors"
 "log/slog"

 "net"
 "net/netip"
 "slices"
	"os"
 "os/signal"
 "syscall"
 "path/filepath"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/hostsecurity"
)

const statusDir = "/run/frontiercloud-host-security"

func sample() ([]byte,error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := struct {
		SelfIPs []string `json:"self_ips,omitempty"`
  State string                         `json:"state"`
		Checked time.Time                    `json:"checked_at"`
		IPv4 []hostsecurity.PublishedPort    `json:"ipv4,omitempty"`
		IPv6 []hostsecurity.PublishedPort    `json:"ipv6,omitempty"`
	}{State: "unavailable"}
	exposure, err := hostsecurity.ReadExposure(ctx, "/proc")
	if err == nil {
		result.IPv4, result.IPv6, err = exposure.CapturePlan()
	}
	if err == nil {
        var addresses []net.Addr
        addresses, err = net.InterfaceAddrs()
        for _, addr := range addresses {
            prefix, parseErr := netip.ParsePrefix(addr.String())
            if parseErr != nil { continue }
            ip := prefix.Addr().Unmap()
            if ip.IsGlobalUnicast() { result.SelfIPs = append(result.SelfIPs, ip.String()) }
        }
        slices.Sort(result.SelfIPs)
        result.SelfIPs = slices.Compact(result.SelfIPs)
    }
    result.Checked = time.Now().UTC()
	if err == nil {
		result.State = "healthy"
	}
	data, marshalErr := json.Marshal(result)
	if marshalErr != nil { return nil,marshalErr }
	return data,err
}

func publish(data []byte) error {
	f,err:=os.CreateTemp(statusDir,".status-")
	if err!=nil { return err }
	defer os.Remove(f.Name())
	_,err=f.Write(data)
	if err==nil { err=f.Chmod(0644) }
	closeErr:=f.Close()
	if err!=nil { return err }
	if closeErr!=nil { return closeErr }
	return os.Rename(f.Name(),filepath.Join(statusDir,"status.json"))
}

func watch(parent context.Context) error {
    policy,err:=os.OpenRoot("/run/frontiercloud-host-policy")
    if err!=nil {return err}
    defer policy.Close()
    socket,err:=hostsecurity.ListenObservations(filepath.Join(statusDir,"events.sock"))
    if err!=nil {return err}
    ctx,cancel:=context.WithCancel(parent)
    defer cancel()
    done:=make(chan error,4)
    start:=func(task func()error){go func(){done<-task()}()}
    start(func()error{return socket.Serve(ctx,10001)})
    var own atomic.Pointer[map[netip.Addr]bool]
    var dropped atomic.Uint64
    send:=func(protocol string,src netip.Addr,port uint16) error {
        err:=socket.Send(hostsecurity.LocalObservation{Protocol:protocol,Source:src,Port:port})
        if err!=nil { dropped.Add(1) }
        return nil
    }
    detector:=hostsecurity.NewPortDetector(hostsecurity.NewExposureMonitor(30*time.Second),hostsecurity.NewAttemptDeduplicator(2*time.Minute,8192),
        func(ctx context.Context)(hostsecurity.Exposure,error){return hostsecurity.ReadExposure(ctx,"/proc")},
        func(_ context.Context,addr netip.Addr)(bool,error){
            ips:=own.Load()
            if ips==nil {return false,hostsecurity.ErrExposureUnknown}
            return (*ips)[addr.Unmap()],nil
        },
        func(_ context.Context,src netip.Addr,port uint16)error{return send("tcp",src,port)},
        hostsecurity.NewUDPSampler(time.Minute,time.Second,1024),
        func(_ context.Context,p hostsecurity.UDPProbe)error{return send("udp",p.Source.Addr(),p.Destination.Port())})
    firewall:=hostsecurity.NewFirewall(func(a netip.Addr)bool{ips:=own.Load();return ips==nil || (*ips)[a.Unmap()]})
    if err:=firewall.Ensure(ctx);err!=nil{cancel(); <-done; return err}
    start(func()error{return firewall.RunEdgePolicy(ctx,policy,time.Second)})
    start(func()error{
        return detector.RunCapture(ctx,hostsecurity.NewCaptureRules(57010),10*time.Second)})
    start(func()error{
        ticker:=time.NewTicker(10*time.Second)
        defer ticker.Stop()
        for {
            data,sampleErr:=sample()
            var report struct{IPs []netip.Addr `json:"self_ips"`}
            if sampleErr==nil && json.Unmarshal(data,&report)==nil && len(report.IPs)>0 {
                ips:=make(map[netip.Addr]bool,len(report.IPs))
                for _,addr:=range report.IPs {ips[addr.Unmap()]=true}
                own.Store(&ips)
            } else {own.Store(nil)}
            if err:=publish(data);err!=nil{return err}
            if n:=dropped.Swap(0);n!=0 {slog.Warn("host observations not delivered","count",n)}
            select {case <-ctx.Done():return ctx.Err();case <-ticker.C:}
        }
    })
    err=<-done
    cancel()
    for range 3 {
        other:=<-done
        if other!=nil && !errors.Is(other,context.Canceled){err=errors.Join(err,other)}
    }
    if parent.Err()!=nil && errors.Is(err,context.Canceled){return nil}
    return err
}

func run() error {
	if len(os.Args)!=2 { return fmt.Errorf("usage: frontiercloud-host-security status|watch") }
	switch os.Args[1] {
	case "status":
		data,err:=sample()
		if _,outErr:=fmt.Fprintln(os.Stdout,string(data));outErr!=nil { return outErr }
		return err
	case "watch":
		if err:=os.MkdirAll(statusDir,0755);err!=nil { return err }
		ctx,cancel:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM)
		defer cancel()
		return watch(ctx)
	default:
		return fmt.Errorf("unknown host security command")
	}
}

func main() {
	if err:=run(); err!=nil { fmt.Fprintln(os.Stderr,err);os.Exit(1) }
}
