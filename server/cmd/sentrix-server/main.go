package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sentrix/server/internal/agents"
	"github.com/sentrix/server/internal/alerts"
	"github.com/sentrix/server/internal/api"
	"github.com/sentrix/server/internal/auth"
	"github.com/sentrix/server/internal/checks"
	"github.com/sentrix/server/internal/containers"
	"github.com/sentrix/server/internal/dashboards"
	"github.com/sentrix/server/internal/databases"
	"github.com/sentrix/server/internal/demo"
	"github.com/sentrix/server/internal/developer"
	"github.com/sentrix/server/internal/forecast"
	"github.com/sentrix/server/internal/health"
	"github.com/sentrix/server/internal/incidents"
	"github.com/sentrix/server/internal/logs"
	"github.com/sentrix/server/internal/metrics"
	"github.com/sentrix/server/internal/network"
	"github.com/sentrix/server/internal/notifications"
	"github.com/sentrix/server/internal/realtime"
	"github.com/sentrix/server/internal/reports"
	"github.com/sentrix/server/internal/security"
	"github.com/sentrix/server/internal/selfmetrics"
	"github.com/sentrix/server/internal/servers"
	"github.com/sentrix/server/internal/services"
	"github.com/sentrix/server/internal/storage"
	"github.com/sentrix/server/internal/traces"
	"github.com/sentrix/server/internal/uptime"
)

func main() {
	slog.Info("Starting SentriX Server...")

	// Finding 7: Validate and initialize JWT configuration at startup (fail-closed in production)
	auth.InitJWT()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Setup Event Bus, WebSocket Hub, and Realtime Ticket Store
	bus := realtime.NewBus()
	realtime.SetDefaultBus(bus)
	hub := realtime.NewHub(bus)
	go hub.Run()
	ticketStore := realtime.NewTicketStore()

	demoRequested := os.Getenv("SENTRIX_DEMO_MODE") == "true"
	for _, arg := range os.Args[1:] {
		if arg == "--demo" {
			demoRequested = true
		}
	}

	dbURL := os.Getenv("DATABASE_URL")
	var pool *pgxpool.Pool
	isDBLive := false

	if dbURL != "" {
		poolConfig, err := pgxpool.ParseConfig(dbURL)
		if err == nil {
			poolConfig.ConnConfig.ConnectTimeout = 2 * time.Second
			p, err := pgxpool.NewWithConfig(ctx, poolConfig)
			if err == nil {
				pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				if pingErr := p.Ping(pingCtx); pingErr == nil {
					pool = p
					isDBLive = true
					slog.Info("Connected to TimescaleDB successfully")

					migrationsDir := os.Getenv("SENTRIX_MIGRATIONS_DIR")
					if migrationsDir == "" {
						for _, dir := range []string{"migrations", "server/migrations", "../server/migrations"} {
							if _, err := os.Stat(dir); err == nil {
								migrationsDir = dir
								break
							}
						}
					}

					if migrationsDir != "" {
						if err := storage.ApplyMigrations(ctx, pool, migrationsDir); err != nil {
							slog.Warn("Failed to run schema migrations", "error", err)
						}
					}

					if err := auth.BootstrapAdmin(ctx, pool); err != nil {
						slog.Warn("Failed to bootstrap admin user", "error", err)
					}

					logs.StartLiveCollectors(context.Background(), pool)
				} else {
					p.Close()
				}
				cancel()
			}
		}
	}

	if pool != nil {
		defer pool.Close()
	}

	if !isDBLive && (!demoRequested || security.IsProduction()) {
		redactedURL := "<unset>"
		if dbURL != "" {
			if u, parseErr := url.Parse(dbURL); parseErr == nil {
				redactedURL = u.Redacted()
			} else {
				redactedURL = "<invalid>"
			}
		}
		slog.Error("FATAL: Failed to connect to database and demo mode was not requested.", "db_url", redactedURL)
		slog.Error("Set DATABASE_URL to a valid PostgreSQL/TimescaleDB connection string. Demo mode is available outside production.")
		os.Exit(1)
	}

	r := chi.NewRouter()
	r.Use(api.RequestIDMiddleware)
	r.Use(func(next http.Handler) http.Handler {
		logged := middleware.Logger(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/ws" {
				next.ServeHTTP(w, r)
				return
			}
			logged.ServeHTTP(w, r)
		})
	})
	r.Use(middleware.Recoverer)
	r.Use(security.SecurityHeaders)
	r.Use(security.CORSMiddleware)
	r.Use(security.LimitBody(4 * 1024 * 1024)) // 4MB request body protection against DoS

	r.Get("/health/live", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"live"}`))
	})

	r.Get("/health/ready", func(w http.ResponseWriter, r *http.Request) {
		if isDBLive {
			if err := pool.Ping(ctx); err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				w.Write([]byte(`{"status":"not ready"}`))
				return
			}
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ready"}`))
	})

	r.Get("/health/startup", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"started"}`))
	})

	// Prometheus & OpenMetrics self-monitoring exposition
	r.Get("/metrics", selfmetrics.HandlePrometheusMetrics())
	r.Get("/self-metrics", selfmetrics.HandleMetrics())

	// Universal 1-line installer: curl -sSL http://<host>/install.sh | sudo bash -s -- --token <TOKEN>
	r.Get("/install.sh", agents.HandleInstallScript())

	// Kubernetes DaemonSet manifest download
	r.Get("/deploy/sentrix-daemonset.yaml", containers.HandleServeK8sDaemonSet())

	if isDBLive {
		// Authenticated OpenTelemetry OTLP/HTTP trace receiver endpoints (accepts Agent token or User JWT)
		r.Group(func(r chi.Router) {
			r.Use(metrics.IngestAuthMiddleware(pool))
			r.Post("/v1/traces", traces.HandleIngestTraces(pool))
			r.Post("/otlp/v1/traces", traces.HandleIngestTraces(pool))
		})
	} else {
		r.Post("/v1/traces", traces.HandleIngestTraces(nil))
		r.Post("/otlp/v1/traces", traces.HandleIngestTraces(nil))
	}

	if isDBLive {
		slog.Info("Mounting persistent database endpoints")

		r.Route("/api/v1", func(r chi.Router) {
			// Public auth routes
			r.Route("/auth", func(r chi.Router) {
				loginLimiter := security.NewRateLimiter(5, 10)
				r.With(security.HTTPRateLimit(loginLimiter, security.IPKey, "Too many login attempts; please slow down")).Post("/login", auth.HandleLogin(pool))
				r.Post("/refresh", auth.HandleRefresh(pool))
				r.Post("/logout", auth.HandleLogout(pool))

				r.Group(func(r chi.Router) {
					r.Use(auth.RequireAuth)
					r.Get("/me", auth.HandleMe())
					r.Post("/password", auth.HandleChangePassword(pool))
					r.Post("/change-password", auth.HandleChangePassword(pool))
					r.Get("/2fa", auth.HandleTOTPStatus(pool))
					r.Post("/2fa/setup", auth.HandleTOTPSetup(pool))
					r.Post("/2fa/enable", auth.HandleTOTPEnable(pool))
					r.Post("/2fa/disable", auth.HandleTOTPDisable(pool))
				})
			})

			// Agent endpoints
			enrollLimiter := security.NewRateLimiter(10, 20)
			r.With(security.HTTPRateLimit(enrollLimiter, security.IPKey, "Too many enrollment requests; please try again later")).Post("/agent/enroll", agents.HandleEnroll(pool))

			// Public agent binary download & K8s DaemonSet manifest for installers
			r.Get("/downloads/agent", agents.HandleDownloadAgent())
			r.Head("/downloads/agent", agents.HandleDownloadAgent())
			r.Get("/kubernetes/daemonset.yaml", containers.HandleServeK8sDaemonSet())

			// Agent-only telemetry & synthetic checks endpoints
			r.Group(func(r chi.Router) {
				r.Use(metrics.AgentAuthMiddleware(pool))
				r.Post("/agent/telemetry", metrics.HandleTelemetry(pool))
				r.Post("/telemetry", metrics.HandleBatchTelemetry(pool))
				r.Post("/telemetry/batch", metrics.HandleBatchTelemetry(pool))
				r.Get("/agent/checks", checks.HandleAgentChecks(pool))
				r.Post("/agent/check-results", checks.HandleAgentCheckResults(pool))
				r.Post("/agent/processes", metrics.HandleAgentProcesses(pool))
				r.Post("/agent/services", checks.HandleAgentServices(pool))
			})

			// Telemetry ingestion endpoints (authenticated via Agent credential OR User JWT)
			ingestLimiter := security.NewRateLimiter(50, 100)
			ingestKey := func(r *http.Request) string {
				if id, ok := metrics.AgentIDFromContext(r.Context()); ok {
					return "agent:" + id
				}
				return security.IPKey(r)
			}
			r.Group(func(r chi.Router) {
				r.Use(metrics.IngestAuthMiddleware(pool))
				r.Use(security.HTTPRateLimit(ingestLimiter, ingestKey, "ingest rate limit exceeded"))
				r.Post("/kubernetes/ingest", containers.HandleIngestK8sMetrics(pool))
				r.Post("/containers/ingest", containers.HandleIngestContainerMetrics(pool))
				r.Post("/apm/metrics", services.HandleIngestAPMMetrics(pool))
				r.Post("/services/{serviceID}/apm", services.HandleIngestServiceAPM(pool))
				r.Post("/traces", traces.HandleIngestTraces(pool))
				r.Post("/otlp/v1/traces", traces.HandleIngestTraces(pool))
				r.Post("/v1/traces", traces.HandleIngestTraces(pool))
			})

			// Authenticated user routes
			r.Group(func(r chi.Router) {
				r.Use(auth.RequireAuth)

				// Read-only monitoring endpoints
				r.Get("/dashboard/summary", health.HandleDashboardSummary(pool))
				r.Get("/servers", servers.HandleListServers(pool))
				r.Get("/servers/{serverID}/metrics", metrics.HandleServerMetrics(pool))
				r.Get("/servers/{serverID}/processes", metrics.HandleServerProcesses(pool))
				r.Get("/servers/{serverID}/logs", logs.HandleServerLogs(pool))
				r.Get("/servers/{serverID}/services", checks.HandleServerServices(pool))
				r.Get("/forecast/disk", forecast.HandleDiskForecast(pool))
				r.Get("/uptime/monitors", uptime.HandleListMonitors(pool))
				r.Get("/reports/weekly", reports.HandleWeeklyReport(pool))
				r.Get("/metrics/query", metrics.HandleQueryMetrics(pool))
				r.Get("/incidents", incidents.HandleListIncidents(pool))
				r.Get("/alerts/rules", alerts.HandleListRules(pool))
				r.Post("/alerts/simulate", alerts.HandleSimulateRule(pool))
				r.Get("/checks", checks.HandleListChecks(pool))
				r.Get("/notifications/channels", notifications.HandleListChannels(pool))
				r.Get("/silences", alerts.HandleListSilences(pool))

				// Services & Infrastructure catalog
				r.Get("/infrastructure", services.HandleGetInfrastructure(pool))

				// Centralized Structured Logs
				r.Get("/logs", logs.HandleSearchLogs(pool))
				r.Get("/logs/services", logs.HandleGetServices(pool))
				r.With(auth.RequireRole("OPERATOR")).Post("/logs/batch", logs.HandleBatchLogs(pool))

				// Distributed Tracing & OpenTelemetry (read)
				r.Get("/traces", traces.HandleListTraces(pool))
				r.Get("/traces/{traceID}", traces.HandleGetTrace(pool))

				// Custom Dashboards & Widgets
				r.Get("/dashboards", dashboards.HandleListDashboards(pool))
				r.Get("/dashboards/{id}", dashboards.HandleGetDashboard(pool))
				r.With(auth.RequireRole("OPERATOR")).Post("/dashboards", dashboards.HandleCreateDashboard(pool))
				r.With(auth.RequireRole("OPERATOR")).Put("/dashboards/{id}", dashboards.HandleUpdateDashboard(pool))
				r.With(auth.RequireRole("OPERATOR")).Delete("/dashboards/{id}", dashboards.HandleDeleteDashboard(pool))
				r.With(auth.RequireRole("OPERATOR")).Post("/dashboards/{id}/widgets", dashboards.HandleAddWidget(pool))
				r.With(auth.RequireRole("OPERATOR")).Delete("/dashboards/{id}/widgets/{widgetId}", dashboards.HandleDeleteWidget(pool))

				// Incident lifecycle & operational actions
				r.With(auth.RequireRole("OPERATOR")).Post("/incidents", incidents.HandleCreateIncident(pool))
				r.Get("/incidents/{incidentID}", incidents.HandleGetIncident(pool))
				r.With(auth.RequireRole("OPERATOR")).Patch("/incidents/{incidentID}", incidents.HandleUpdateIncident(pool))
				r.With(auth.RequireRole("OPERATOR")).Post("/incidents/{incidentID}/ack", incidents.HandleAcknowledge(pool))
				r.With(auth.RequireRole("OPERATOR")).Patch("/incidents/{incidentID}/acknowledge", incidents.HandleAcknowledge(pool))
				r.With(auth.RequireRole("OPERATOR")).Post("/incidents/{incidentID}/investigate", incidents.HandleInvestigate(pool))
				r.With(auth.RequireRole("OPERATOR")).Post("/incidents/{incidentID}/resolve", incidents.HandleResolve(pool))
				r.With(auth.RequireRole("OPERATOR")).Patch("/incidents/{incidentID}/resolve", incidents.HandleResolve(pool))
				r.With(auth.RequireRole("OPERATOR")).Post("/incidents/{incidentID}/notes", incidents.HandleAddComment(pool))
				r.With(auth.RequireRole("OPERATOR")).Post("/incidents/{incidentID}/comments", incidents.HandleAddComment(pool))
				r.With(auth.RequireRole("OPERATOR")).Post("/incidents/{incidentID}/postmortem", incidents.HandleSavePostmortem(pool))

				// Agent Fleet Management (read)
				r.Get("/agents", agents.HandleListAgents(pool))

				// Containers & Kubernetes (read)
				r.Get("/containers", containers.HandleListContainers(pool))
				r.Get("/kubernetes/overview", containers.HandleGetK8sOverview(pool))
				r.Get("/kubernetes/nodes", containers.HandleGetK8sNodes(pool))
				r.Get("/kubernetes/workloads", containers.HandleGetK8sWorkloads(pool))

				// Operational Runbooks & Safe Automation (read)

				// Phase 15: Enterprise Identity & Security Center
				r.Get("/security/sessions", auth.HandleListSessions(pool))
				r.Post("/security/sessions/{id}/revoke", auth.HandleRevokeSession(pool))

				// API documentation
				r.Get("/openapi.json", developer.HandleGetOpenAPISpec(pool))

				// Phase 21: Advanced Database & Network Diagnostics
				r.With(auth.RequireRole("OPERATOR")).Get("/databases/postgres", databases.HandleGetPostgresDiagnostics(pool))
				r.With(auth.RequireRole("OPERATOR")).Post("/databases/slow-queries/ingest", databases.HandleIngestSlowQueries(pool))
				r.Get("/network/diagnostics", network.HandleGetNetworkDiagnostics(pool))
				r.With(auth.RequireRole("OPERATOR")).Post("/network/flows/ingest", network.HandleIngestNetworkFlows(pool))

				// Checks management
				r.With(auth.RequireRole("OPERATOR")).Post("/checks", checks.HandleCreateCheck(pool))
				r.With(auth.RequireRole("OPERATOR")).Patch("/checks/{checkID}", checks.HandleUpdateCheck(pool))
				r.With(auth.RequireRole("OPERATOR")).Delete("/checks/{checkID}", checks.HandleDeleteCheck(pool))

				// Realtime ticket
				r.Post("/realtime/ticket", realtime.HandleIssueTicket(ticketStore))
				r.Post("/auth/ws-ticket", realtime.HandleIssueTicket(ticketStore))

				// Operator + Admin: alert rules, silences, diagnostics, and automation execution
				r.Group(func(r chi.Router) {
					r.Use(auth.RequireRole("ADMIN", "OPERATOR"))

					r.Post("/alerts/rules", alerts.HandleCreateRule(pool))
					r.Patch("/alerts/rules/{ruleID}", alerts.HandleUpdateRule(pool))
					r.Delete("/alerts/rules/{ruleID}", alerts.HandleDeleteRule(pool))

					r.Post("/silences", alerts.HandleCreateSilence(pool))

					r.Post("/uptime/monitors", uptime.HandleCreateMonitor(pool, uptime.ProbePublic))
					r.Patch("/uptime/monitors/{monitorID}", uptime.HandleUpdateMonitor(pool))
					r.Delete("/uptime/monitors/{monitorID}", uptime.HandleDeleteMonitor(pool))
					r.Post("/uptime/monitors/{monitorID}/check", uptime.HandleCheckNow(pool, uptime.ProbePublic))
					r.Delete("/silences/{silenceID}", alerts.HandleDeleteSilence(pool))
					r.Get("/audit-logs", auth.HandleGetAuditLogs(pool))

				})

				// Admin only: server deletion, user management, agent lifecycle, enrollment tokens, channels
				r.Group(func(r chi.Router) {
					r.Use(auth.RequireRole("ADMIN"))

					r.Delete("/servers/{serverID}", servers.HandleDeleteServer(pool))

					r.Get("/users", auth.HandleListUsers(pool))
					r.Post("/users", auth.HandleCreateUser(pool))
					r.Post("/users/invite", auth.HandleCreateUser(pool))
					r.Delete("/users/{userID}", auth.HandleDeleteUser(pool))

					r.Post("/agents/enrollment-tokens", agents.HandleCreateEnrollmentToken(pool))
					r.Get("/agents/enrollment-tokens", agents.HandleListEnrollmentTokens(pool))
					r.Post("/agents/{agentID}/rotate-credential", agents.HandleRotateCredential(pool))
					r.Post("/agents/{agentID}/reactivate", agents.HandleReactivateAgent(pool))
					r.Post("/agents/{agentID}/revoke", agents.HandleRevokeAgent(pool))

					r.Post("/notifications/channels", notifications.HandleCreateChannel(pool))
					r.Delete("/notifications/channels/{channelID}", notifications.HandleDeleteChannel(pool))
					r.Post("/notifications/channels/{channelID}/test", notifications.HandleTestChannel(pool))
					r.Post("/notifications/channels/test", notifications.HandleTestChannel(pool))

					r.Get("/notifications/jobs", notifications.HandleListJobs(pool))
					r.Post("/reports/weekly/send", reports.HandleSendWeeklyReport(pool))
				})
			})

			// WebSocket endpoint
			r.Get("/ws", realtime.HandleWebSocket(hub, ticketStore))
		})

		// Background workers
		go alerts.StartEngine(ctx, pool)
		go notifications.StartWorker(ctx, pool)
		go servers.StartStatusMonitor(ctx, pool)
		go forecast.StartMonitor(ctx, pool)
		go uptime.StartRunner(ctx, pool)
		go reports.StartScheduler(ctx, pool)
	} else {
		slog.Warn("Database not connected; running in Standalone Demo Mode with live simulation!")
		traces.EnableDemoMode()
		containers.EnableDemoMode()

		r.Route("/api/v1", func(apiRouter chi.Router) {
			demo.RegisterDemoRoutes(apiRouter, bus, hub, ticketStore)
		})

		go demo.StartSimulator(ctx, bus)
	}

	// Serve built web frontend (SPA fallback)
	webDir := os.Getenv("SENTRIX_WEB_DIR")
	if webDir == "" {
		for _, dir := range []string{"../web/dist", "web/dist", "../../web/dist"} {
			if _, err := os.Stat(filepath.Join(dir, "index.html")); err == nil {
				webDir = dir
				break
			}
		}
	}

	if webDir != "" {
		slog.Info("Serving web dashboard frontend", "directory", webDir)
		fileServer := http.FileServer(http.Dir(webDir))
		r.Get("/*", func(w http.ResponseWriter, r *http.Request) {
			cleanPath := filepath.Clean(r.URL.Path)
			targetPath := filepath.Join(webDir, cleanPath)
			rel, err := filepath.Rel(webDir, targetPath)
			if err != nil || strings.HasPrefix(rel, "..") {
				http.ServeFile(w, r, filepath.Join(webDir, "index.html"))
				return
			}
			if info, err := os.Stat(targetPath); os.IsNotExist(err) || info.IsDir() {
				http.ServeFile(w, r, filepath.Join(webDir, "index.html"))
				return
			}
			fileServer.ServeHTTP(w, r)
		})
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	isDemo := !isDBLive
	listenHost := os.Getenv("HOST")
	if isDemo {
		// Finding 2: In demo mode, bind to 127.0.0.1 by default. Require explicit override and strong custom password if exposed externally.
		if listenHost == "" {
			if strings.EqualFold(os.Getenv("SENTRIX_DEMO_ALLOW_EXTERNAL"), "true") {
				listenHost = "" // all interfaces
				demoPass := os.Getenv("SENTRIX_DEMO_PASSWORD")
				if demoPass == "" || demoPass == "admin12345" {
					slog.Error("FATAL: External demo access (SENTRIX_DEMO_ALLOW_EXTERNAL=true) requires a custom non-default SENTRIX_DEMO_PASSWORD. Aborting startup.")
					os.Exit(1)
				}
			} else {
				listenHost = "127.0.0.1"
				slog.Info("Demo mode active: bound to loopback interface 127.0.0.1 for security. Pass SENTRIX_DEMO_ALLOW_EXTERNAL=true and set custom SENTRIX_DEMO_PASSWORD to expose externally.")
			}
		}
	}

	listenAddr := net.JoinHostPort(listenHost, port)

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           r,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20, // 1MB header limit
	}

	go func() {
		displayHost := listenHost
		if displayHost == "" {
			displayHost = "localhost"
		}
		slog.Info("SentriX Server listening", "url", "http://"+displayHost+":"+port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("Server failed", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	slog.Info("Shutting down server...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("Server forced shutdown", "error", err)
	}

	slog.Info("Server exited cleanly")
}
