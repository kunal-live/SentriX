# Launch SentriX on a public domain

The public URL serves the SentriX sign-in page. Dashboards and fleet data require a SentriX account.

## Server and DNS

Use a Linux VPS with Docker Engine and the Compose plugin. Point the chosen hostname's DNS record to the VPS. Allow inbound TCP 80 and 443 so Caddy can issue and renew the certificate and redirect HTTP to HTTPS. Limit SSH to your administration network where practical. The Compose stack publishes no ports for SentriX or PostgreSQL.

## First deployment

Clone the repository on the VPS. From the repository root, create a deployment environment file with restricted permissions.

```sh
umask 077
cp deploy/compose/public.env.example deploy/compose/public.env
```

Fill in the public hostname, administrator email, and three distinct secrets in that file. Use a hex database password because Compose inserts it into the PostgreSQL connection URL. Save the administrator credential in your password manager. The bootstrap settings create the first administrator on an empty database. An existing account keeps its current password.

```sh
docker compose --env-file deploy/compose/public.env -f deploy/compose/compose.public.yml up -d --build
docker compose --env-file deploy/compose/public.env -f deploy/compose/compose.public.yml ps
```

This creates a separate database volume for the public deployment. If the public site needs data from an existing installation, restore a verified backup before admitting users. Back up this database before upgrades.

## Launch checks

1. Open the public HTTPS address from another network and sign in with the administrator account. Enable two-factor authentication.
2. Confirm `/metrics` and `/health/ready` return 404 at the public hostname. Use Compose logs for internal troubleshooting.
3. Confirm the dashboard updates over its WebSocket connection. Enroll remote agents only after the HTTPS address and an agent distribution are available.

See [Caddy's automatic HTTPS requirements](https://caddyserver.com/docs/automatic-https#hostname-requirements) and the [backup and upgrade guide](upgrade.md).
