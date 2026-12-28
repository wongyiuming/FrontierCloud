package main

import (
	"context"
	"errors"
	"net"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/admin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/diagnostics"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/httpapi"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/karaoke"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/media"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/noderetirement"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/observation"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/recording"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/security"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/sitecontrol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/stun"
)

// runtimeHTTP is the single production registration path, also exercised by
// route and behavior acceptance. It does not alter startup admission policy.
type runtimeHTTP struct {
	Observations *observation.Service
	Probes       *stun.Probes
	Database     store.Store
	Identity     *node.Identity
	Media        *media.Service
	Control      *node.Service
	Recordings   *recording.Storage
	Manager      *recording.Manager
	Security     *security.Service
	Redis        *redis.Client
	Resolver     *network.Resolver
}

func newRuntimeHTTP(settings config.Config, services runtimeHTTP) (*gin.Engine, func() error, error) {
	if settings.DeploymentMode == config.DeploymentStorage {
		return newStorageHTTP(settings, services)
	}
	database, identity := services.Database, services.Identity
	mediaService, controlService := services.Media, services.Control
	recordingStorage, recordingManager := services.Recordings, services.Manager
	securityService, redisClient := services.Security, services.Redis
	resolver := services.Resolver
	if database == nil || identity == nil || mediaService == nil || controlService == nil || recordingStorage == nil || recordingManager == nil || securityService == nil || redisClient == nil || resolver == nil {
		return nil, nil, errors.New("incomplete native HTTP services")
	}
	var closers []func() error
	closeHTTP := func() error {
		var result error
		for i := len(closers) - 1; i >= 0; i-- {
			result = errors.Join(result, closers[i]())
		}
		closers = nil
		return result
	}
	ready := false
	defer func() {
		if !ready {
			_ = closeHTTP()
		}
	}()
	handler := httpapi.NewWithResolver(func(ctx context.Context) error {
		if err := database.Ping(ctx); err != nil {
			return err
		}
		if err := mediaService.Ready(ctx); err != nil {
			return err
		}
		if err := recordingStorage.Ready(ctx); err != nil {
			return err
		}
		return securityService.Ready(ctx)
	}, func(ctx context.Context) error {
		return redisClient.Ping(ctx).Err()
	}, resolver, httpapi.SecurityMiddleware(securityService, resolver))
	closeRetirementGate, err := httpapi.RegisterNodeRetirementBarrier(handler, settings, controlService)
	if err != nil {
		return nil, nil, err
	}
	closers = append(closers, closeRetirementGate)
	public, err := httpapi.RegisterPublic(handler, settings, mediaService)
	if err != nil {
		return nil, nil, err
	}
	closers = append(closers, public.Close)
	public.ConfigureNetwork(controlService)
	adminService, err := admin.New(settings, admin.NewRedisCache(redisClient), database.Admin())
	if err != nil {
		return nil, nil, err
	}
	adminHTTP, err := httpapi.RegisterAdmin(handler, settings, adminService, public, identity)
	if err != nil {
		return nil, nil, err
	}
	accountsHTTP := httpapi.RegisterKaraokeAccounts(handler, karaoke.New(database.Karaoke(), database.Nodes(), karaoke.NewRedisCache(redisClient)), public, adminHTTP, resolver)
	public.RegisterDeliveryAdmission(handler, redisClient)
	httpapi.RegisterAdminNodes(handler, adminHTTP, controlService)
	httpapi.RegisterAdminRetirement(handler, adminHTTP, &noderetirement.Service{Repository: database.Pool().(store.RetirementRepository), Nodes: database.Nodes(), Client: controlService})
	httpapi.RegisterOperational(handler, adminHTTP)
	httpapi.RegisterPlaybackDiagnostics(handler, settings, resolver, controlService, adminHTTP, diagnostics.New())
	siteService, err := sitecontrol.Open(settings.DataRoot)
	if err != nil {
		return nil, nil, err
	}
	closers = append(closers, siteService.Close)
	httpapi.RegisterSiteAdmin(handler, adminHTTP, siteService)
	httpapi.RegisterSecurityAdmin(handler, adminHTTP, securityService)
	httpapi.RegisterKaraokeRecordings(handler, accountsHTTP, recordingManager, recordingStorage)
	httpapi.RegisterKaraokeMedia(handler, public, resolver)
	httpapi.RegisterNodeRecordings(handler, settings, resolver, controlService, recordingStorage)
	httpapi.RegisterNodeIdentity(handler, settings, resolver, controlService)
	observations := services.Observations
	if observations == nil {
		observations = observation.New(database.Observations(), redisClient, settings.WebRTCCooldown)
	}
	httpapi.RegisterNodeControl(handler, settings, resolver, controlService, observations, nil, securityService)
	httpapi.RegisterNodeMedia(handler, settings, resolver, controlService, mediaService)
	httpapi.RegisterNodeStorage(handler, settings, resolver, controlService, mediaService)
	closeInventory, err := httpapi.RegisterNodePhysicalInventory(handler, settings, resolver, controlService, database.Pool().(store.PhysicalInventoryRepository), mediaService.InventoryRoot(), recordingStorage.InventoryRoot())
	if err != nil {
		return nil, nil, err
	}
	closers = append(closers, closeInventory)
	closeRetirement, err := httpapi.RegisterNodeRetirementPeer(handler, settings, resolver, controlService, database.Pool(), mediaService, recordingStorage)
	if err != nil {
		return nil, nil, err
	}
	closers = append(closers, closeRetirement)
	httpapi.RegisterObservations(handler, adminHTTP, observations, resolver, controlService, &httpapi.MasterProbe{URL: "stun:" + net.JoinHostPort(settings.ServerName, strconv.Itoa(settings.STUNPort)), Probes: services.Probes})
	if settings.TLSEnabled {
		// Initialize the durable public tuple before switching to the
		// read-only admission path. Existing selections remain unchanged.
		if identity.Role == "Master" {
			ctx := context.Background()
			if err := controlService.ConfigureIngressSelectionReadiness(ctx, mediaService.AcquireIngressRead); err != nil {
				return nil, nil, err
			}
			if _, err := controlService.CurrentPublicIngress(ctx); err != nil {
				return nil, nil, err
			}
		}
		controlService.ConfigureMasterRelayObservation(controlService.MasterRelayObservationValid)
		if err := controlService.ConfigureMasterResourceReadiness(settings.MasterResourceOrigin, func(ctx context.Context, ingress store.PublicIngress, mode, origin string) error {
			if !controlService.IngressSelectionConfigured() {
				return store.ErrNodeState
			}
			if err := mediaService.Ready(ctx); err != nil {
				return err
			}
			return controlService.VerifyMasterResourceReadiness(ctx, ingress, mode, origin)
		}); err != nil {
			return nil, nil, err
		}
	}

	ready = true
	return handler, closeHTTP, nil
}
