# Deploying GoMeet On k3s

Plain manifests in `deploy/k3s/`, applied with `kubectl apply -k deploy/k3s/`. They run one GoMeet pod in namespace `gomeet`, store SQLite on a `local-path` PersistentVolumeClaim mounted at `/data`, and publish the app through k3s's bundled Traefik with HTTPS.

| File | Purpose |
| --- | --- |
| `kustomization.yaml` | Lists the resources below; optional `images:` override. |
| `namespace.yaml` | Namespace `gomeet`. |
| `configmap.yaml` | Non-secret settings (`GOMEET_*`). |
| `secret.example.yaml` | Template for the `gomeet-secrets` Secret (SMTP, Google). Not applied by kustomize. |
| `pvc.yaml` | 1Gi `local-path` volume for `/data/gomeet.db`. |
| `deployment.yaml` | 1 replica, `Recreate`, non-root `999:999`, read-only root filesystem, probes. |
| `service.yaml` | ClusterIP Service `gomeet` on port 80. |
| `middleware.yaml` | Traefik HTTP to HTTPS redirect. |
| `ingress.yaml` | Traefik Ingress with cert-manager TLS. |

Read `docs/PRODUCTION.md` for the general production rules; this page only covers what is different on k3s.

## Prerequisites

- k3s with its default Traefik and `local-path` storage class.
- A DNS name you control, for example `meet.example.com`, pointing at the k3s node (point it only after the first admin exists).
- cert-manager with a `ClusterIssuer` named `letsencrypt`, or one of the alternatives in the comments of `deploy/k3s/ingress.yaml`.
- An SMTP server that supports STARTTLS (usually port 587).

## 1. Get The Image Onto k3s

Option A, build on the k3s node and import it into k3s containerd:

```bash
docker build -t gomeet:local \
  --build-arg VERSION=$(git describe --tags --always) \
  --build-arg COMMIT=$(git rev-parse --short HEAD) .
docker save gomeet:local | sudo k3s ctr images import -
```

The manifests use `image: gomeet:local` with `imagePullPolicy: IfNotPresent`, so k3s uses the imported image. Re-import on every node the pod may land on (with `local-path`, the pod stays on the node that holds its volume).

Option B, push to a registry and override the image in `deploy/k3s/kustomization.yaml`:

```yaml
images:
  - name: gomeet:local
    newName: registry.example.com/gomeet
    newTag: v1.0.0   # or digest: sha256:...
```

For a private registry, configure `/etc/rancher/k3s/registries.yaml` on the node or add an `imagePullSecrets` entry. Production releases should use an immutable tag or digest (see `docs/RELEASE.md`).

## 2. Create The Secret

```bash
kubectl apply -f deploy/k3s/namespace.yaml
cp deploy/k3s/secret.example.yaml deploy/k3s/secret.yaml   # git-ignored
$EDITOR deploy/k3s/secret.yaml
kubectl apply -f deploy/k3s/secret.yaml
```

Or from an env file (`KEY=value` per line, no quotes):

```bash
kubectl -n gomeet create secret generic gomeet-secrets --from-env-file=gomeet-secrets.env
```

The Secret must contain `GOMEET_SMTP_HOST`, `GOMEET_SMTP_PORT`, `GOMEET_SMTP_FROM` and `GOMEET_SMTP_REQUIRE_TLS=true`. `GOMEET_SMTP_USERNAME` and `GOMEET_SMTP_PASSWORD` are optional but must be set together. The pod does not start until `gomeet-secrets` exists.

`GOMEET_GOOGLE_CLIENT_ID` and `GOMEET_GOOGLE_CLIENT_SECRET` are optional and enable Google Calendar write-back (full setup in `docs/GOOGLE_CALENDAR.md`). In Google Cloud Console create an OAuth client of type "Web application" with the authorized redirect URI `<GOMEET_PUBLIC_URL>/app/google/callback`, for example `https://meet.example.com/app/google/callback`.

## 3. Set Your Domain

Replace `meet.example.com` in two places:

- `deploy/k3s/configmap.yaml`: `GOMEET_PUBLIC_URL: "https://meet.example.com"`
- `deploy/k3s/ingress.yaml`: `tls.hosts` and `rules.host`

`GOMEET_TRUSTED_PROXY_CIDRS` is `10.42.0.0/16`, the default k3s pod CIDR where the Traefik pod runs. Change it if your cluster uses a different `--cluster-cidr`.

## 4. Apply

```bash
kubectl kustomize deploy/k3s/            # optional: review the rendered YAML
kubectl apply -k deploy/k3s/
kubectl -n gomeet rollout status deploy/gomeet
kubectl -n gomeet logs deploy/gomeet
```

A configuration error shows up in the logs as `load config: ...` and the pod restarts. The production rules are listed in `docs/PRODUCTION.md`.

## 5. Bootstrap The First Admin

Production does not serve `/setup`. Create the first admin inside the running pod before publishing DNS:

```bash
kubectl -n gomeet exec deploy/gomeet -- gomeet bootstrap-admin \
  -email admin@example.com -name Admin -password '<generated-strong-password>'
```

The password must be at least 8 characters. Command-line arguments may be kept in shell history; use a fresh generated password. Reset a password later with `gomeet reset-password -email EMAIL -password PASSWORD` the same way.

## 6. Verify

```bash
kubectl -n gomeet port-forward svc/gomeet 8080:80 &
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/readyz
```

After DNS points at the node and the certificate is issued (`kubectl -n gomeet get certificate` with cert-manager):

```bash
curl -I http://meet.example.com/healthz     # expect a permanent redirect to https
curl -fsS https://meet.example.com/readyz
```

Sign in at `/login`, open `/admin/status`, and use the email test form to send a test message. Then follow "First 15 Minutes After Install" in `README.md`.

## Backups

The image includes the `sqlite3` CLI, so use SQLite's online backup while the pod runs:

```bash
mkdir -p backups
backup="backups/gomeet-$(date +%F-%H%M%S).db"
kubectl -n gomeet exec deploy/gomeet -- sqlite3 /data/gomeet.db ".backup /data/gomeet-backup.db"
kubectl -n gomeet exec deploy/gomeet -- cat /data/gomeet-backup.db > "$backup"
kubectl -n gomeet exec deploy/gomeet -- rm -f /data/gomeet-backup.db
sqlite3 "$backup" 'PRAGMA integrity_check;'   # optional, needs local sqlite3
```

Run this from cron on a trusted host and copy the files to encrypted off-site storage. The database contains calendar URLs and personal data; protect backups like the Secret.

Restore from a `.backup` file:

```bash
kubectl -n gomeet scale deploy/gomeet --replicas=0
kubectl -n gomeet wait --for=delete pod -l app.kubernetes.io/name=gomeet --timeout=60s
kubectl -n gomeet run gomeet-restore --image=gomeet:local --image-pull-policy=IfNotPresent --restart=Never \
  --overrides='{"spec":{"securityContext":{"runAsUser":999,"runAsGroup":999,"fsGroup":999},"containers":[{"name":"gomeet-restore","image":"gomeet:local","command":["sleep","3600"],"volumeMounts":[{"name":"data","mountPath":"/data"}]}],"volumes":[{"name":"data","persistentVolumeClaim":{"claimName":"gomeet-data"}}]}}'
kubectl -n gomeet wait --for=condition=Ready pod/gomeet-restore --timeout=60s
kubectl -n gomeet exec gomeet-restore -- rm -f /data/gomeet.db /data/gomeet.db-wal /data/gomeet.db-shm
kubectl -n gomeet exec -i gomeet-restore -- sh -c 'cat > /data/gomeet.db && chmod 0600 /data/gomeet.db' < backups/gomeet.db
kubectl -n gomeet exec gomeet-restore -- sqlite3 /data/gomeet.db 'PRAGMA integrity_check; PRAGMA foreign_key_check;'
kubectl -n gomeet delete pod gomeet-restore
kubectl -n gomeet scale deploy/gomeet --replicas=1
kubectl -n gomeet rollout status deploy/gomeet
```

## Upgrades

Take a backup first. Then import or push the new image and roll it out:

```bash
docker build -t gomeet:local . && docker save gomeet:local | sudo k3s ctr images import -
kubectl -n gomeet rollout restart deploy/gomeet
kubectl -n gomeet rollout status deploy/gomeet
```

With a registry, change `newTag`/`digest` in `kustomization.yaml` and run `kubectl apply -k deploy/k3s/`. The `Recreate` strategy stops the old pod before the new one starts, so there is a short outage and never two processes on one SQLite file. Migrations run on startup.

Roll back by deploying the previous image tag or digest. If the new release ran incompatible migrations, also restore the pre-upgrade backup. Keep the previous image available until the upgrade is verified; a mutable `gomeet:local` tag cannot be rolled back, so use version tags for production.

After changing `configmap.yaml` or the Secret, run `kubectl apply -k deploy/k3s/` and `kubectl -n gomeet rollout restart deploy/gomeet`; env changes are only read at startup.

## Notes

- Client IPs: GoMeet trusts `X-Forwarded-For` only from `10.42.0.0/16`. k3s's default ServiceLB uses `externalTrafficPolicy: Cluster`, so Traefik may see the node address instead of the real client. For real client IPs, set `externalTrafficPolicy: Local` on the Traefik Service through a k3s `HelmChartConfig`. Any pod in the cluster can also reach the Service and send forwarding headers; on a shared cluster, add a NetworkPolicy that allows ingress to `gomeet` only from Traefik in `kube-system`.
- The root filesystem is read-only; only `/data` (PVC) and `/tmp` (in-memory, 64Mi) are writable.
- `local-path` data lives on one node under `/var/lib/rancher/k3s/storage`. Deleting the PVC or the namespace deletes the database.
- If Traefik's CRDs are not installed (`--disable traefik`), remove `middleware.yaml` from `kustomization.yaml` and the middleware annotation from `ingress.yaml`, and use your own ingress controller.
