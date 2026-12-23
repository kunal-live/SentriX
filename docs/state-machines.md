# State machines

This page records the stateful flows in SentriX, their persisted state, and the code that applies their transitions. State names are strings in the database/API for compatibility; the listed transition rules are the source of truth for allowed movement.

## Server heartbeat

`ONLINE -> SUSPECT -> OFFLINE`, with recovery transitions `OFFLINE -> ONLINE` or `OFFLINE -> SUSPECT` and `SUSPECT -> ONLINE`. `servers.status` is derived from `last_seen_at`: under 30 seconds is `ONLINE`, 30–60 seconds is `SUSPECT`, otherwise `OFFLINE`. The reconciliation worker publishes events only when the derived status changes. See `server/internal/servers/monitor.go`.

## Incidents

`OPEN -> INVESTIGATING | ACKNOWLEDGED | RESOLVED`; `INVESTIGATING -> ACKNOWLEDGED | RESOLVED`; `ACKNOWLEDGED -> INVESTIGATING | RESOLVED`; `RESOLVED -> CLOSED | OPEN`; `CLOSED` is terminal. User transitions use `server/internal/incidents/lifecycle.go`; the investigation endpoint locks the row and uses that same validator. Alert, check, forecast, and server-offline automation resolve incidents only from active states. See `server/internal/incidents/crud.go`, `handler.go`, and the automated incident producers.

## Alert rules

`OK -> PENDING`; `PENDING -> OK | FIRING`; `FIRING -> OK`; `RESOLVED -> PENDING`. Self-transitions refresh evaluation data. A sustained breach, cooldown, and silence window gate movement to `FIRING`. The transition table is enforced before alert state persistence in `server/internal/alerts/lifecycle.go` and `engine.go`.

## Health checks

`OK -> PENDING | FAILING`; `PENDING -> OK | FAILING`; `FAILING -> OK`. Consecutive failure and success thresholds gate the `FAILING` and recovery transitions. The transition table is enforced before persistence in `server/internal/checks/lifecycle.go` and `engine.go`.

## Website uptime monitors

`PENDING -> UP | DOWN`; `UP -> DOWN | PENDING`; `DOWN -> UP | PENDING`. A failed probe increments a counter and only changes to `DOWN` at the configured threshold. Editing the URL or disabling a monitor resets it to `PENDING`. The transition table is enforced by the runner in `server/internal/uptime/lifecycle.go` and `runner.go`.

Certificate notification tracking is a separate boolean lifecycle: not alerted -> alerted when the certificate enters its warning window; alerted -> not alerted after renewal moves it outside that window.

## Runbook executions

`PENDING_APPROVAL -> RUNNING | COMPLETED | FAILED`; `RUNNING -> COMPLETED | FAILED`; terminal states are `COMPLETED` and `FAILED`. The transition table and approval checks are in `server/internal/automation/handler.go`. Current simulated safe executions can complete immediately; approval-required executions remain pending until the approval endpoint completes them.

## Notification jobs

`PENDING | RETRYING -> SENT | RETRYING | FAILED`. Attempts and `next_attempt_at` schedule retries; exhaustion and permanent channel/configuration errors move to `FAILED`. A lease delays other workers while delivery is in progress. See `server/internal/notifications/worker.go`.

## Login lockout

The effective states are `NORMAL` and `LOCKED`. Failures 5, 7, and 9 set lock durations of 15 minutes, 1 hour, and 24 hours. A valid login clears the counter; an expired lock also resets it. The counter, lock timestamp, and transitions are implemented in `server/internal/auth/login_attempts.go` and checked by `handlers.go`.

## Agent enrollment and credentials

Enrollment tokens move from available to used, revoked, or expired; enrollment atomically consumes only an available, unexpired token. Agent credentials move `ACTIVE -> REVOKED -> ACTIVE` through the explicit revoke/reactivate operations; credential rotation is blocked while revoked. See `server/internal/agents/handler.go` and `management.go`.

## Agent transport

The local transport states are `ONLINE`, `DRAINING`, and `SPOOLING`. A queued backlog enters `DRAINING`; network retry failure enters `SPOOLING`; successful delivery returns to `ONLINE` when empty or remains `DRAINING` while backlog remains. Invalid payload responses are dropped, and credential rejection terminates the process. See `agent/src/main.c` and `agent/src/core/transport.c`.
