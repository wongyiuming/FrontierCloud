package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/logsafe"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/bootstrap"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/certificate"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/certmanager"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/logexport"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/maintenance"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/media"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/observation"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/recording"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/security"
	storecontract "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	sqlitestore "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/stun"
	"path/filepath"
)

func main() {
	if err := command(os.Args[1:]); err != nil {
		slog.Error("FrontierCloud stopped", "error_type", logsafe.ErrorType(err))
		os.Exit(1)
	}
}

func command(arguments []string) error {
	name := "serve"
	if len(arguments) > 0 {
		name = arguments[0]
	}
	switch name {
	case "serve":
		return serve()
	case "init-secrets":
		settings, err := config.Load()
		if err != nil {
			return err
		}
		if err := checkPlainLayout(settings); err != nil {
			return err
		}
		return guardedCommand(settings, func(context.Context) error { return bootstrap.InitializeSecrets(settings.SecretsDirectory) })
	case "init-media":
		settings, err := config.Load()
		if err != nil {
			return err
		}
		if err := checkPlainLayout(settings); err != nil {
			return err
		}
		return guardedCommand(settings, func(ctx context.Context) error { return bootstrap.InitializeMediaContext(ctx, settings.DataRoot) })
	case "healthcheck":
		return healthcheck()
	case "certificate-agent":
		return certificateAgentCommand(arguments[1:])
	case "init-certificate":
		return initializeCertificateVolumes(arguments[1:])
	case "certificate-healthcheck":
		if len(arguments) != 1 {
			return errors.New("certificate-healthcheck accepts no arguments")
		}
		return certificateHealthcheck()
	case "certificate-status":
		if len(arguments) != 1 {
			return errors.New("certificate-status accepts no arguments")
		}
		return certificateContainerStatus(os.Stdout)
	case "certificate-ready":
		if len(arguments) != 1 {
			return errors.New("certificate-ready accepts no arguments")
		}
		v, err := queryCertificateContainerStatus()
		if err != nil {
			return err
		}
		if !v.ControllerRunning || v.Enabled && (!v.HTTPSReady || !v.ServingMatches) {
			return errors.New("automatic TLS has not verified the serving certificate")
		}
		return nil
	case "certificate-renew":
		if len(arguments) != 1 {
			return errors.New("certificate-renew accepts no arguments")
		}
		return certificateContainerRenew(os.Stdout)
	case "storage-pair":
		if len(arguments) != 1 {
			return errors.New("storage-pair accepts no arguments")
		}
		return storagePairCommand(os.Stdout)
	case "storage-status":
		if len(arguments) != 1 {
			return errors.New("storage-status accepts no arguments")
		}
		return storageStatusCommand(os.Stdout)
	case "recovery-verify":
		if len(arguments) != 1 {
			return errors.New("recovery-verify accepts no arguments")
		}
		return recoveryVerifyCommand(os.Stdout)
	case "storage-endpoint", "storage-rebind":
		return storageEndpointCommand(name, arguments[1:], os.Stdout)
	case "delete-storage-recording":
		return deleteStorageRecordingCommand(arguments[1:], os.Stdout)
	case "delete-owned-recording":
		return deleteOwnedRecordingCommand(arguments[1:], os.Stdout)
	case "maintenance":
		return maintenanceCommand(arguments[1:], os.Stdout)
	case "drain-rename-history":
		return drainRenameCommand(arguments[1:], os.Stdout)
	default:
		return fmt.Errorf("unknown command %q", name)
	}
}

func serve() (serveErr error) {
	settings, err := config.Load()
	if err != nil {
		return err
	}
	level := slog.LevelInfo
	switch settings.LogLevel {
	case "DEBUG":
		level = slog.LevelDebug
	case "WARNING":
		level = slog.LevelWarn
	case "ERROR":
		level = slog.LevelError
	case "CRITICAL":
		level = slog.Level(12)
	}
	options := &slog.HandlerOptions{Level: level}
	var logging slog.Handler = slog.NewJSONHandler(os.Stdout, options)
	if settings.LogFormat == "text" {
		logging = slog.NewTextHandler(os.Stdout, options)
	}
	slog.SetDefault(slog.New(logging))
	if err := checkPlainLayout(settings); err != nil {
		return err
	}
	gate, err := maintenance.Open(settings.DataRoot)
	if err != nil {
		return err
	}
	defer gate.Close()
	parent, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if settings.TLSEnabled {
		if err := preparePlainRuntime(parent, settings, gate); err != nil {
			return fmt.Errorf("initialize plain deployment: %w", err)
		}
	}
	runtime, err := gate.Runtime(parent)
	if err != nil {
		return err
	}
	defer runtime.Close()
	shutdown := runtime.Context()
	database, err := openRuntimeStore(shutdown, settings)
	if err != nil {
		return err
	}
	defer database.Close()
	initialization, cancelInitialization := context.WithTimeout(shutdown, 90*time.Second)
	defer cancelInitialization()
	if err := initializeRuntimeSchema(initialization, database, settings); err != nil {
		return fmt.Errorf("initialize runtime schema: %w", err)
	}
	mediaRoot := filepath.Join(settings.DataRoot, "media")
	identity, err := openRuntimeIdentity(initialization, database, settings)
	if err != nil {
		return fmt.Errorf("open runtime identity: %w", err)
	}
	if err := runtimeIdentityTransport(settings, identity); err != nil {
		return err
	}
	role := strings.ToLower(identity.Role)
	if settings.DeploymentMode == config.DeploymentStorage {
		role = settings.StorageTransport
	}
	exporter, exportErr := logexport.Start(os.Getenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"),
		settings.SecretsDirectory, os.Getenv("OTEL_EXPORTER_OTLP_LOGS_HEADERS"),
		role, os.Getenv("INSTANCE_NAME"), slog.Default())
	if exportErr != nil {
		slog.Warn("OTLP log export disabled", "reason", exportErr.Error())
	} else if exporter != nil {
		local := slog.Default()
		slog.SetDefault(slog.New(logexport.Handler(logging, exporter.Emit)))
		defer func() {
			slog.SetDefault(local)
			exporter.Close(serveErr)
		}()
	}
	if err := identity.CheckNativeRuntime(initialization, settings.DataRoot); err != nil {
		return err
	}
	if settings.DeploymentMode == config.DeploymentStorage &&
		settings.StorageTransport == "direct" && settings.FollowerResourceOrigin == "" {
		settings.FollowerResourceOrigin = settings.StorageEndpoint
	}
	mediaService, err := media.NewContext(shutdown, mediaRoot, database.Media(), identity)
	if err != nil {
		return fmt.Errorf("open runtime media: %w", err)
	}
	defer mediaService.Close()
	mediaService.ConfigureCatalogCache(time.Duration(settings.MediaCatalogCacheTTL) * time.Second)

	var redisClient *redis.Client
	if settings.DeploymentMode != config.DeploymentStorage {
		redisOptions, err := redis.ParseURL(settings.RedisURL)
		if err != nil {
			return err
		}
		redisOptions.ContextTimeoutEnabled = true
		redisOptions.MaxRetries = 1
		redisOptions.DialTimeout = 2 * time.Second
		redisOptions.ReadTimeout = 2 * time.Second
		redisOptions.WriteTimeout = 2 * time.Second
		redisClient = redis.NewClient(redisOptions)
		defer redisClient.Close()
	}

	resolver, err := network.New(settings.TrustedProxyNetworks)
	if err != nil {
		return err
	}
	ingressEdgeResolver, err := network.New(settings.PublicIngressTrustedProxyNetworks)
	if err != nil {
		return fmt.Errorf("invalid PUBLIC_INGRESS_TRUSTED_PROXY_NETWORKS: %w", err)
	}
	controlTransport := node.NewTransport()
	defer controlTransport.Close()
	controlService := node.NewService(database.Nodes(), identity, controlTransport)
	controlService.ConfigureNativeTransportReadiness(func(ctx context.Context, relation storecontract.Relationship, mode string) error {
		if mode == "Relay" && identity.Role == "Master" && !settings.NginxMedia {
			return storecontract.ErrNodeState
		}
		return controlService.VerifyNativeTransportReadiness(ctx, relation, mode)
	})
	if identity.Role == "Master" {
		controlService.EnableInitialNativeTransport()
	}
	if settings.FollowerResourceOrigin != "" {
		if !settings.TLSEnabled {
			return errors.New("FOLLOWER_RESOURCE_ORIGIN requires TLS")
		}
		if err := node.ValidateFollowerResourceOrigin(settings.FollowerResourceOrigin); err != nil {
			return fmt.Errorf("invalid FOLLOWER_RESOURCE_ORIGIN: %w", err)
		}
	}
	if settings.FollowerIngressOrigin != "" {
		if !settings.TLSEnabled || settings.DeploymentMode != config.DeploymentStorage {
			return errors.New("FOLLOWER_INGRESS_ORIGIN requires TLS and storage deployment")
		}
		if err := node.ValidateFollowerIngressOrigin(settings.FollowerIngressOrigin); err != nil {
			return fmt.Errorf("invalid FOLLOWER_INGRESS_ORIGIN: %w", err)
		}
	}
	if settings.TLSEnabled {
		if err := controlService.ConfigurePublicOrigin(settings.PublicOrigin); err != nil && identity.Role == "Master" {
			return err
		}
		if identity.Role == "Master" {
			if err := controlService.ConfigureSelectedAdminOrigin(context.Background(), settings.AdminOrigin); err != nil {
				return err
			}
		}
	}
	mediaService.ConfigureCluster(database.Nodes(), database.Pool(), controlService)
	recordingsRoot, err := os.OpenRoot(filepath.Join(settings.DataRoot, "recordings"))
	if err != nil {
		return err
	}
	defer recordingsRoot.Close()
	controlService.ConfigureVolumes(database.Pool(), mediaService, recordingsRoot)
	recordingStorage, err := recording.NewContext(shutdown, recordingsRoot, database.Recordings(), database.Nodes())
	if err != nil {
		return fmt.Errorf("open runtime recording storage: %w", err)
	}
	var recordingManager *recording.Manager
	if settings.DeploymentMode != config.DeploymentStorage {
		recordingManager = recording.NewManager(database.Recordings(), database.Karaoke(), database.Nodes(), database.Pool(), controlService, recordingStorage)
	}
	var securityService *security.Service
	if settings.DeploymentMode != config.DeploymentStorage {
		securityService, err = security.New(settings, database.Security())
		if err != nil {
			return err
		}
		defer securityService.Close()
		edgeInit, edgeCancel := context.WithTimeout(shutdown, 15*time.Second)
		err = securityService.PublishInitial(edgeInit)
		edgeCancel()
		if err != nil {
			return err
		}
	}
	var probes *stun.Probes
	var observations *observation.Service
	var storageTLS *certmanager.Serving
	var certificateMonitor *certificate.AutomaticMonitor
	client := certificate.UnixClient{Socket: certmanager.ControlSocket, Hostname: settings.ServerName}
	certificateMonitor = certificate.NewAutomaticMonitor(client, settings.ServerName, settings.TLSEnabled)
	certificateDone := make(chan struct{})
	go func() { defer close(certificateDone); certificateMonitor.Run(shutdown) }()
	defer func() { stop(); <-certificateDone }()
	controlService.ConfigureNetwork(0, certificateMonitor, certificateMonitor.Status, database.Admin())
	if settings.DeploymentMode == config.DeploymentStorage {
		storageTLS = certmanager.NewServing(settings.ServerName)
		if err = controlService.ConfigureStorageTransport(settings.StorageTransport); err != nil {
			return err
		}
	} else {
		observations = observation.New(database.Observations(), redisClient, settings.WebRTCCooldown)
	}
	{
		address, err := net.ResolveUDPAddr("udp", fmt.Sprintf(":%d", settings.STUNPort))
		if err != nil {
			return err
		}
		conn, err := net.ListenUDP("udp", address)
		if err != nil {
			slog.Warn("STUN unavailable; HTTPS remains independent")
		} else {
			controlService.SetSTUNPort(settings.STUNPort)
			probes = stun.NewProbes()
			reportDone := make(chan struct{})
			go func() {
				defer close(reportDone)
				for {
					select {
					case <-shutdown.Done():
						return
					case receipt := <-probes.Results():
						var err error
						if observations != nil {
							err = observations.CompleteNodeProbe(shutdown, receipt.ProbeID, receipt.Relationship, receipt.Source, receipt.Observed)
						} else {
							err = controlService.ReportObservation(shutdown, receipt.Relationship, receipt.ProbeID, receipt.Source, receipt.Observed)
						}
						if err != nil && shutdown.Err() == nil {
							slog.Debug("ICE observation not recorded")
						}
					}
				}
			}()
			stunDone := make(chan struct{})
			go func() {
				defer close(stunDone)
				defer controlService.SetSTUNPort(0)
				if stun.ServeProbes(shutdown, conn, probes) != nil && shutdown.Err() == nil {
					slog.Warn("STUN stopped; HTTPS remains independent")
				}
			}()
			defer func() { stop(); conn.Close(); <-stunDone; <-reportDone }()
		}
	}
	admission, cancelAdmission := context.WithTimeout(shutdown, 15*time.Second)
	err = identity.RecordNativeRuntime(admission, settings.DataRoot)
	if err == nil && settings.DeploymentMode == config.DeploymentStorage {
		err = controlService.InitializeStorage(admission, settings.StorageEndpoint)
	}
	cancelAdmission()
	if err != nil {
		return err
	}
	if settings.FollowerResourceOrigin != "" {
		if err := controlService.ConfigureFollowerResourceOrigin(settings.FollowerResourceOrigin); err != nil {
			return fmt.Errorf("invalid FOLLOWER_RESOURCE_ORIGIN: %w", err)
		}
	}
	handler, closeHTTP, err := newRuntimeHTTP(settings, runtimeHTTP{Observations: observations, Probes: probes, Database: database, Identity: identity, Media: mediaService, Control: controlService, Recordings: recordingStorage, Manager: recordingManager, Security: securityService, Redis: redisClient, Resolver: resolver})
	if err != nil {
		return fmt.Errorf("register native HTTP runtime: %w", err)
	}
	defer closeHTTP()
	var servedHandler http.Handler = handler
	if settings.DeploymentMode != config.DeploymentStorage {
		servedHandler = masterIngressEdgeWithControls(handler, controlService, ingressEdgeResolver, nil, settings.TLSEnabled)
	} else {
		peerIngress := newPeerIngressHTTP(handler, controlService, settings)
		peerIngress.recordingControlsReady = settings.TLSEnabled
		defer peerIngress.Close()
		servedHandler = peerIngress
		if settings.FollowerIngressOrigin != "" {
			if err := controlService.ConfigureFollowerIngressCandidate(settings.FollowerIngressOrigin); err != nil {
				return err
			}
		}
	}
	server := &http.Server{
		Addr:              settings.HTTPAddress,
		Handler:           runtime.Handler(servedHandler),
		BaseContext:       func(net.Listener) context.Context { return shutdown },
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	if securityService != nil {
		hostIdentity, readErr := database.Nodes().ReadIdentity(shutdown)
		if readErr != nil {
			return readErr
		}
		observationCtx, stopObservations := context.WithCancel(shutdown)
		observationsDone := make(chan struct{})
		go func() {
			defer close(observationsDone)
			securityService.RunHostObservations(observationCtx, hostIdentity.ID)
		}()
		defer func() { stopObservations(); <-observationsDone }()
	} else if settings.DeploymentMode == config.DeploymentStorage {
		observationCtx, stopObservations := context.WithCancel(shutdown)
		done := make(chan struct{})
		go func() {
			defer close(done)
			security.RunHostObservationReceiver(observationCtx, os.Getenv("HOST_SECURITY_STATUS_FILE"), controlService.ReportHostObservation)
		}()
		defer func() { stopObservations(); <-done }()
	}
	publisherDone := make(chan struct{})
	go func() {
		defer close(publisherDone)
		if securityService != nil {
			securityService.Run(shutdown)
		} else if settings.DeploymentMode == config.DeploymentStorage {
			security.RunPolicyReplica(shutdown, settings.DataRoot, controlService.FetchHostPolicy)
		}
	}()
	deletionDone := make(chan struct{})
	go func() {
		defer close(deletionDone)
		mediaService.RunGlobalDeletes(shutdown)
	}()
	uploadRecoveryDone := make(chan struct{})
	go func() {
		defer close(uploadRecoveryDone)
		mediaService.RunUploadRecovery(shutdown)
	}()
	recordingDone := make(chan struct{})
	go func() {
		defer close(recordingDone)
		if settings.DeploymentMode != config.DeploymentStorage {
			recordingManager.Run(shutdown)
		}
	}()
	controlDone := make(chan struct{})
	go func() {
		defer close(controlDone)
		controlService.Run(shutdown)
	}()
	defer func() {
		stop()
		<-publisherDone
		<-deletionDone
		<-uploadRecoveryDone
		<-recordingDone
		<-controlDone
	}()
	// Cancel handlers, close network bodies, then join them BEFORE service roots
	// or the lifecycle lease close. Even ignored-context cleanup holds the fence.
	defer func() { runtime.Stop(); server.Close(); runtime.WaitHTTP() }()
	if err := shutdown.Err(); err != nil {
		return err
	}
	errorsChannel := make(chan error, 1)
	listener, err := listenHTTP(settings.HTTPAddress)
	if err != nil {
		return err
	}
	defer listener.Close()
	if exporter != nil && settings.HTTPAddress == builtinEdgeAddress {
		closeEdgeLog, err := logexport.ListenEdge(filepath.Join(filepath.Dir(network.BuiltinEdgeSocket), "log.sock"), exporter.Emit)
		if err != nil {
			slog.Warn("Nginx log export unavailable", "error_type", logsafe.ErrorType(err))
		} else {
			defer closeEdgeLog()
		}
	}
	if settings.DeploymentMode == config.DeploymentStorage {
		server.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: storageTLS.GetCertificate}
		go func() { errorsChannel <- server.ServeTLS(listener, "", "") }()
		// Pair lifetime begins only after the serving certificate has passed
		// a real handshake. Issuance delay never consumes its five-minute TTL.
		pairingDone := make(chan struct{})
		go func() {
			defer close(pairingDone)
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-shutdown.Done():
					return
				case <-ticker.C:
					if !certificateMonitor.Status().HTTPSReady {
						continue
					}
					ctx, cancel := context.WithTimeout(shutdown, 5*time.Second)
					err := printStoragePair(ctx, controlService, database.Nodes(), os.Stdout)
					cancel()
					if err != nil {
						slog.Warn("storage pairing package generation failed; retrying after HTTPS readiness")
						continue
					}
					return
				}
			}
		}()
		defer func() { stop(); <-pairingDone }()
	} else {
		go func() { errorsChannel <- server.Serve(listener) }()
	}
	slog.Info("FrontierCloud Go runtime started", "address", settings.HTTPAddress, "database", database.Backend())
	select {
	case err := <-errorsChannel:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-shutdown.Done():
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(ctx)
	}
}

func runtimeIdentityTransport(settings config.Config, identity *node.Identity) error {
	if identity == nil {
		return storecontract.ErrNodeState
	}
	switch identity.Role {
	case "Standalone":
		return nil
	case "Master", "Follower":
		if !settings.TLSEnabled {
			return errors.New("fixed Master/Follower identity requires HTTPS; restore TLS_ENABLED, role is never reset automatically")
		}
		if identity.Role == "Follower" && settings.DeploymentMode != config.DeploymentStorage {
			return errors.New("storage identities require only_stroge; business Follower deployment is retired")
		}
		if _, err := node.Endpoint(identity.Endpoint); err != nil {
			return err
		}
		if identity.Role == "Master" {
			if _, err := node.MasterEndpoint(identity.Endpoint); err != nil {
				return err
			}
		}
		return nil
	default:
		return storecontract.ErrNodeState
	}
}

func healthcheck() error {
	settings, err := config.Load()
	if err != nil {
		return err
	}
	response, err := healthResponse(settings)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("health endpoint returned %d", response.StatusCode)
	}
	return nil
}

func healthResponse(settings config.Config) (*http.Response, error) {
	client := &http.Client{Timeout: 3 * time.Second}
	if settings.HTTPAddress == builtinEdgeAddress && settings.DeploymentMode == config.DeploymentBusiness {
		return edgeHealthResponse(client, network.BuiltinEdgeSocket)
	}
	address, err := healthAddress(settings.HTTPAddress)
	if err != nil {
		return nil, err
	}
	scheme := "http"
	if settings.DeploymentMode == config.DeploymentStorage {
		client, err = storageHealthClient(settings)
		if err != nil {
			return nil, err
		}
		scheme = "https"
	}
	return client.Get(scheme + "://" + address + "/health/ready")
}

func healthAddress(address string) (string, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", fmt.Errorf("invalid HTTP_ADDR: %w", err)
	}
	if host == "" || host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	if host == "::" {
		host = "::1"
	}
	return net.JoinHostPort(host, port), nil
}

func openStore(settings config.Config) (storecontract.Store, error) {
	db, err := sqlitestore.Open(settings.SQLitePath)
	if err != nil {
		return nil, err
	}
	return db, nil
}
