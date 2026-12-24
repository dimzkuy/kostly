package router

import (
	"net/http"

	"github.com/dimzkuy/kostly/internal/config"
	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/dimzkuy/kostly/internal/modules/auth"
	"github.com/dimzkuy/kostly/internal/modules/bookings"
	"github.com/dimzkuy/kostly/internal/modules/facilities"
	"github.com/dimzkuy/kostly/internal/modules/notifications"
	"github.com/dimzkuy/kostly/internal/modules/properties"
	"github.com/dimzkuy/kostly/internal/shared/response"
	"github.com/dimzkuy/kostly/internal/storage"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

// New creates and configures the Gin engine with middleware and routes.
// cfg controls Gin mode and CORS origins.
// pool and verifier are injected here without creating global connections.
func New(cfg *config.Config, pool *pgxpool.Pool, verifier middleware.TokenVerifier) *gin.Engine {
	if cfg.AppEnv == "production" {
		gin.SetMode(gin.ReleaseMode)
	} else {
		gin.SetMode(gin.DebugMode)
	}

	r := gin.New()
	r.HandleMethodNotAllowed = true
	r.Use(gin.Logger())
	r.Use(gin.Recovery())
	r.Use(middleware.CORS(cfg.CORSAllowedOrigins))

	r.NoRoute(func(c *gin.Context) {
		response.Error(c, http.StatusNotFound, "RESOURCE_NOT_FOUND", "Endpoint not found.")
	})
	r.NoMethod(func(c *gin.Context) {
		response.Error(c, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "HTTP method is not allowed for this endpoint.")
	})

	// /health is intentionally outside /api/v1 so infrastructure probes
	// (load balancers, container orchestrators) can reach it without an
	// API version prefix.
	r.GET("/health", healthHandler)

	api := r.Group("/api/v1")
	_ = api // Public module routes (discovery, facilities) will be registered here.

	authMiddleware := middleware.RequireVerifiedUser(
		verifier,
		middleware.NewPostgresProfileRepository(pool),
	)
	protected := api.Group("")
	protected.Use(authMiddleware)

	var storageClient storage.Client
	if cfg.StorageConfigured() {
		storageClient = storage.NewSupabaseClient(cfg.SupabaseURL, cfg.SupabaseServiceRoleKey)
	}

	authRepo := auth.NewRepository(pool)
	authService := auth.NewServiceWithStorage(authRepo, storageClient, cfg.SupabaseAvatarBucket, cfg.SupabaseAvatarSignedURLTTL)
	authHandler := auth.NewHandler(authService)

	api.POST("/auth/provision", middleware.RequireFirebaseToken(verifier), authHandler.Provision)
	protected.GET("/me", authHandler.GetMe)
	protected.PATCH("/me", authHandler.UpdateMe)
	protected.POST("/me/avatar", authHandler.UploadAvatar)
	protected.DELETE("/me/avatar", authHandler.DeleteAvatar)

	facilitiesRepo := facilities.NewRepository(pool)
	facilitiesService := facilities.NewService(facilitiesRepo)
	facilitiesHandler := facilities.NewHandler(facilitiesService)
	protected.GET("/facilities", facilitiesHandler.List)

	propertiesRepo := properties.NewRepository(pool)
	propertiesService := properties.NewService(propertiesRepo, storageClient, cfg.SupabaseKostPhotosBucket, cfg.SupabaseAvatarSignedURLTTL)
	propertiesHandler := properties.NewHandler(propertiesService)
	protected.GET("/properties", propertiesHandler.ListPublished)
	protected.GET("/properties/:id", propertiesHandler.GetByID)

	ownerRoutes := protected.Group("/owner")
	ownerRoutes.Use(middleware.RequireRole(middleware.RoleOwner))
	ownerRoutes.GET("/properties", propertiesHandler.ListOwner)
	ownerRoutes.GET("/properties/:id", propertiesHandler.GetOwner)
	ownerRoutes.POST("/properties", propertiesHandler.Create)
	ownerRoutes.PATCH("/properties/:id", propertiesHandler.UpdateOwner)
	ownerRoutes.DELETE("/properties/:id", propertiesHandler.DeleteOwner)

	bookingsRepo := bookings.NewRepository(pool)
	bookingsService := bookings.NewService(bookingsRepo, storageClient, cfg.SupabaseKostPhotosBucket, cfg.SupabaseAvatarSignedURLTTL)
	bookingsHandler := bookings.NewHandler(bookingsService)

	tenantRoutes := protected.Group("")
	tenantRoutes.Use(middleware.RequireRole(middleware.RoleTenant))
	tenantRoutes.POST("/bookings", bookingsHandler.Create)
	tenantRoutes.GET("/bookings", bookingsHandler.ListTenant)
	tenantRoutes.PATCH("/bookings/:id/cancel", bookingsHandler.Cancel)

	ownerRoutes.GET("/bookings", bookingsHandler.ListOwner)
	ownerRoutes.PATCH("/bookings/:id/approve", bookingsHandler.Approve)
	ownerRoutes.PATCH("/bookings/:id/reject", bookingsHandler.Reject)

	notificationsRepo := notifications.NewRepository(pool)
	notificationsService := notifications.NewService(notificationsRepo)
	notificationsHandler := notifications.NewHandler(notificationsService)
	protected.GET("/notifications", notificationsHandler.List)
	protected.PATCH("/notifications/read-all", notificationsHandler.MarkAllAsRead)
	protected.PATCH("/notifications/:id/read", notificationsHandler.MarkAsRead)

	return r
}

func healthHandler(c *gin.Context) {
	response.Success(c, http.StatusOK, gin.H{
		"status":  "healthy",
		"service": "kostly-api",
	})
}
