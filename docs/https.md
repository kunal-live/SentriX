# Serving SentriX over HTTPS (Caddy)

SentriX listens on plain HTTP (port 8080 by default). Put a reverse proxy with
TLS in front of it so passwords, two-factor codes and session cookies are
encrypted. These steps assume Caddy, which gets and renews a free Let's Encrypt
certificate automatically.

The example uses `sentrix.example.com`; replace it with your own sub-domain.

## 1. Point a DNS name at the server

At your DNS provider, add an **A record**:

| Name      | Type | Value                  |
|-----------|------|------------------------|
| `sentrix` | A    | your server's public IP |

Wait until `nslookup sentrix.example.com` returns that IP. Caddy can only get
a certificate once the name resolves.

## 2. Add a site block to the Caddyfile

If Caddy runs **in Docker** (for example a container named `ping-caddy`), it
reaches services on the host through the Docker bridge gateway, usually
`172.18.0.1`. Find the Caddyfile on the host:

```bash
docker inspect ping-caddy --format '{{range .Mounts}}{{.Source}} -> {{.Destination}}{{"\n"}}{{end}}'
```

Add this block to that file:

```caddy
sentrix.example.com {
    encode gzip
    reverse_proxy 172.18.0.1:8080
}
```

If Caddy runs directly on the host, use `reverse_proxy 127.0.0.1:8080`
instead. Caddy forwards WebSocket upgrades and the `X-Forwarded-*` headers
automatically.

Check the file is valid, then reload Caddy:

```bash
docker exec ping-caddy caddy validate --config /etc/caddy/Caddyfile
docker exec ping-caddy caddy reload --config /etc/caddy/Caddyfile
```

## 3. Tell SentriX its public address and trust the proxy

Edit `/etc/sentrix/server.env`:

```bash
SENTRIX_PUBLIC_URL=https://sentrix.example.com
# The proxy's address range, so login rate limiting and audit logs see the
# real client IP from X-Forwarded-For instead of the proxy's IP.
SENTRIX_TRUSTED_PROXIES=172.18.0.0/16
```

Use `SENTRIX_TRUSTED_PROXIES=127.0.0.1/32` together with
`SENTRIX_TRUST_LOOPBACK_PROXY=true` if Caddy runs on the host itself.

Restart: `systemctl restart sentrix-server`

Open `https://sentrix.example.com`. The login page shows
"Encrypted connection (HTTPS)" at the bottom.

## 4. Move agents to HTTPS

Agents enrolled with the old `http://IP:8080` address keep working while port
8080 is open. To move one to HTTPS, create a new enrollment token in the
dashboard (**Fleet Overview -> Enroll Node**) and run the one-line installer on
that server again. With `SENTRIX_PUBLIC_URL` set, the command now uses
`https://` and the agent verifies the certificate.

## 5. Close the plain-HTTP port (after all agents are moved)

Once no agent uses `http://IP:8080` any more, allow port 8080 only from the
Docker network so the dashboard is reachable only through HTTPS:

```bash
ufw status numbered                       # find the rule that allows 8080
ufw allow from 172.18.0.0/16 to any port 8080 proto tcp
ufw delete allow 8080/tcp                 # or: ufw delete <number>
```

## 6. Turn on two-factor login

Sign in over HTTPS, open **My Account & 2FA** in the sidebar and follow the
steps. If you lose your phone, an admin with database access can switch it off:

```bash
docker exec -it sentrix-db psql -U sentrix -d sentrix \
  -c "UPDATE users SET totp_enabled = false, totp_secret = NULL WHERE email = 'you@example.com';"
```

(Adjust the container name and credentials to match your database.)
