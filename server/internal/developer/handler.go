package developer

import (
	"encoding/json"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
)

func HandleGetOpenAPISpec(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		spec := map[string]any{
			"openapi": "3.0.3",
			"info": map[string]any{
				"title":       "SentriX Enterprise Observability API",
				"version":     "1.1.0",
				"description": "High-throughput, programmatic REST and OTLP ingestion API for SentriX Enterprise Observability Platform.",
			},
			"paths": map[string]any{
				"/api/v1/metrics/query": map[string]any{
					"get": map[string]any{"summary": "Query multi-node cross-comparison telemetry"},
				},
				"/api/v1/telemetry/batch": map[string]any{
					"post": map[string]any{"summary": "Batch ingest metric samples from agents or OTEL collectors"},
				},
				"/api/v1/incidents": map[string]any{
					"get":  map[string]any{"summary": "List operational incidents"},
					"post": map[string]any{"summary": "Trigger automated incident"},
				},
				"/api/v1/incidents/{incidentID}": map[string]any{
					"get": map[string]any{"summary": "Get incident details and root cause analysis"},
				},
				"/api/v1/containers/ingest": map[string]any{
					"post": map[string]any{"summary": "Ingest container telemetry from an authenticated collector"},
				},
				"/api/v1/kubernetes/ingest": map[string]any{
					"post": map[string]any{"summary": "Ingest Kubernetes telemetry from an authenticated collector"},
				},
			},
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(spec)
	}
}
