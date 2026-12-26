# Automatic node TLS

Set `TLS_ENABLED=true` for a Master. Storage requires it. The Go
controller manages ACME issuance, renewal and recovery. Use a public DNS name
or bare public IP in `SERVER_NAME`. DNS names need working public DNS. Both
identity types need public TCP 80 for HTTP-01 and outbound access to the CA.
Each node must also reach its own advertised HTTPS address.

Master Nginx keeps TCP 80/443 published, forwards challenges to the private
controller and checks the served certificate at loopback and the public origin.
Direct Storage uses native Go HTTPS on 443. Relay Storage requires an explicit
high port such as 8443 in [storage Compose](../README.md).
The storage certificate agent uses host networking and binds TCP 80 only
during validation. A busy port causes a retry. No plaintext business or Admin
endpoint is exposed during TLS bootstrap.

## Public IP identities and shared hosts

Public IP identities use the Let's Encrypt `shortlived` profile.
The controller selects it automatically and rejects an
IP certificate whose total validity exceeds seven days. It checks IP SANs with
normal chain, identity, time and key validation. It never substitutes a DNS SAN
or disables TLS verification. Private, loopback, link-local, multicast and
reserved IP identities, IPv6 zones, bracketed literals, URLs and ports are not
SERVER_NAME values. Enclose IPv6 literals in brackets in HTTPS URLs.
An IP change requires fresh authorization just as a DNS identity change does.

The README installer uses IPv4. For dual-stack Master HTTP and HTTPS, use
the [Master example](../.env.example) with `PUBLIC_BIND_ADDRESS=0.0.0.0`,
`MASTER_PUBLIC_IPV6=true` and `MASTER_PUBLIC_IPV6_BIND_ADDRESS=::`. Verify
both A and AAAA records, Docker IPv6 routing, and HTTP-01 reachability on
both addresses. These Master options do not change storage port bindings
or add an IPv6 STUN binding. Verify each node's published addresses before
advertising them.

The controller admits an IP certificate into its cache only after the complete
new key and chain pass these checks. A CA response violating the selected
profile is rejected before replacing the prior cache. The diagnostic code is
`certificate_issuance_invalid`. The valid old serving pair remains available
while the library retries. Certificate-cache write failures remain a separate
`certificate_cache_unwritable` condition.

IP renewal uses the library's ARI information when available, a five-minute
maintenance check and a half-lifetime fallback renewal window. IP certificates
have a much shorter recovery margin than ordinary DNS certificates. An occupied
80 causes a visible failure and bounded retry. An existing valid serving pair
remains available. Persistent occupation or repeated collisions can still
prevent renewal and eventually expire that pair. No controller stops another
application, shares its account/key storage or assumes that an occupied port
can answer this deployment's challenge.

Keep TCP 80 available for future validation. The controller cannot share
another project's certificate, keys or HTTP-01 listener. Review the
[host requirements](../protocol/v2/native-deployment.md#host-requirements)
before colocating any other service.

Private account/cache/journal, controller socket and complete published pairs
use three separate persistent project volumes. The account is root-private.
Serving consumers mount the published volume read-only. Updates publish a
validated generation before atomically changing its pointer. Go uses
`GetCertificate` for new connections. Nginx validates and gracefully reloads
its local configuration with a serialized control helper.
A serving TLS handshake independently verifies hostname, chain and fingerprint.
Older generations are reclaimed only after that proof, preserving failed-load
recovery. Back up all three volumes with the deployment's identity and data.

## Read-only Admin facts and downloads

Node management shows DISABLED, PENDING, VALIDATING, ISSUING, ACTIVE, RENEWING,
DEGRADED or FAILED, plus actual SAN, issuer, validity, remaining lifetime,
renewal result/plan, last error, controller liveness and serving agreement.
HTTPS availability and agreement with the newly managed generation are separate
facts. A valid old certificate can keep service available during a failed reload.
A process being alive is never proof that HTTPS is ready.

An administrator can download a node's certificate and private key.
The authenticated, CSRF-protected action is audited and returns no-store
responses. Storage wraps its complete validated pair to a fresh browser P-256
key using HKDF-SHA256 and AES-256-GCM. The Master forwards only ciphertext.
The browser decrypts and saves one PEM bundle. Fresh wrapping
keys/nonces and authenticated hostname/fingerprint/request nonce bind the export.
There is no upload, certificate/path selection, manual renewal or disable action.
Protect downloaded private material just as the node's private backup.

## Diagnostics

Run the commands in the project directory with the role selected in .env.

```sh
# Master or storage
docker compose exec -T certificate-agent /app/frontiercloud certificate-status
docker compose exec -T web /app/frontiercloud certificate-ready
docker compose logs --tail 100 certificate-agent
# Master only
docker compose logs --tail 100 nginx
```

Generate pairing packages only on demand with `storage-pair` in a private terminal. The running service does not print them.

`certificate-healthcheck` checks controller liveness. With TLS enabled,
`certificate-ready` also requires a verified HTTPS handshake and agreement
with the managed fingerprint. Storage Web health uses a local TLS probe, so
check controller readiness separately before [pairing](../README.md).
If readiness fails, inspect DNS, NAT loopback and any TLS proxy that might
serve a different certificate. The controller retries bounded operations.

Check HTTP-01 reachability, DNS authorization, CA rate limits, system time
and certificate volume permissions. CertMagic handles ACME transactions,
storage locking, renewal scheduling and ARI when the CA supplies it. Failed
renewals preserve a valid old serving pair. Nginx logs `nginx_validation` or
`nginx_reload` for failed switches. The controller checks the replacement
through a real handshake.

Certificate path overrides and manual renewal are retired. Business ports
are fixed at 80/443.

## Development verification

`scripts/test-storage-certificate-containers.sh` runs Master, Direct and Relay
fixtures with a private CA and isolated Docker networks. It exercises HTTP-01,
certificate and key persistence, real TLS handshakes, serving container
recreation, renewal failure and recovery. Record any skipped IPv6 cases
separately. These fixtures cannot establish public CA issuance, reachability
through the host firewall or behavior under real DNS propagation.
