# Oracle Cloud setup (Always Free)

Provisioning for the single-host stack in `docs/deploy.md`: one Always Free
A1 Flex (ARM64) VM running `compose.prod.yaml`. Two files do the host work:

- `deploy/oracle/cloud-init.yaml` — host bootstrap (Docker, ports, `.env` with generated secrets)
- `deploy/oracle/*.tf` — minimal OCI Terraform (VCN, firewall, ARM VM with cloud-init)

Everything stays inside Oracle Always Free (1 OCPU / 6 GB A1, 50 GB boot
volume, VCN/networking). No managed services, no paid features.

## What cloud-init does

Runs once on first boot (log: `/var/log/tc-bootstrap.log`):

1. Installs `rsync`, `openssl`, `iptables-persistent` and Docker Engine +
   Compose plugin from Docker's official apt repo (arm64).
2. Adds `ubuntu` to the `docker` group.
3. Opens TCP 80/443 in the host iptables (Oracle Ubuntu images reject them by
   default) and adds a FORWARD accept for Docker's published-port NAT; saves
   rules with `netfilter-persistent`.
4. Creates `/opt/tennis-connect` owned by `ubuntu`.
5. Writes `/opt/tennis-connect/.env` (chmod 600) with random
   `POSTGRES_PASSWORD`, `EMAIL_ENCRYPTION_KEY`, `EMAIL_HMAC_KEY`, and
   placeholders `REPLACE_ME_DOMAIN` / empty `RESEND_API_KEY`. Never overwrites
   an existing `.env`.

It is also standalone: paste it into the Console's "Create instance" wizard
if you skip Terraform.

## What Terraform creates

- VCN `10.0.0.0/16`, public subnet `10.0.1.0/24`, internet gateway, route table
- Security list: ingress TCP 22 (`ssh_cidr`), 80 and 443 from anywhere; all egress
- `VM.Standard.A1.Flex` 1 OCPU / 6 GB, Ubuntu 24.04 ARM64 (newest matching image),
  50 GB boot volume, public IPv4
- The cloud-init above as instance `user_data`
- Your `~/.ssh/tennis-oracle.pub` as `ubuntu`'s authorized key
- Outputs: `public_ip`, `ssh_command`

## Steps

1. **Sign up** at `cloud.oracle.com` (Always Free). Pick home region
   `uk-london-1` (immutable) and verify with a card/phone.
2. **SSH key** (once, local):
   ```sh
   ssh-keygen -t ed25519 -f ~/.ssh/tennis-oracle -C tennis-oracle
   ```
3. **Run Terraform** — easiest in OCI Cloud Shell (browser terminal,
   Terraform preinstalled and authenticated):
   ```sh
   # upload deploy/oracle/ into Cloud Shell, then:
   cd deploy/oracle
   cp terraform.tfvars.example terraform.tfvars
   # edit terraform.tfvars: tenancy_ocid (Console -> Profile -> Tenancy)
   terraform init
   terraform plan
   terraform apply
   ```
   If the provider complains `did not find a proper configuration for key
   id`, set `oci_config_profile = "uk-london-1"` in `terraform.tfvars` and
   re-run. If the instance fails with `Out of host capacity`, change
   `availability_domain_number` to 2 or 3 and re-apply (retry later if all
   full). Locally instead of Cloud Shell, configure OCI API-key auth
   (`~/.oci/config`, `oci setup config`); provider auth is standard.
4. **Fill `.env`** on the host (Cloud Shell output gives the IP; `ubuntu@`):
   ```sh
   ssh -i ~/.ssh/tennis-oracle ubuntu@<PUBLIC_IP>
   nano /opt/tennis-connect/.env
   ```
   Replace all three `REPLACE_ME_DOMAIN` occurrences with your domain, and
   set `RESEND_API_KEY` (verify the sender domain at resend.com). Leave the
   generated DB password and keys alone. Web Push (VAPID) is optional; leave
   blank unless enabling push.
5. **DNS**: A record `<domain>` -> `<PUBLIC_IP>`.
6. **GitHub secrets** (repo Settings -> Secrets and variables -> Actions):
   `DEPLOY_HOST=<PUBLIC_IP>`, `DEPLOY_USER=ubuntu`,
   `DEPLOY_SSH_KEY=<contents of ~/.ssh/tennis-oracle>`; optional
   `DEPLOY_KNOWN_HOSTS`.
7. **First deploy**: repo Actions -> Deploy -> Run workflow (or merge a green
   change to `main`). The workflow rsyncs `compose.prod.yaml`, `Caddyfile`,
   `migrations/`, `scripts/` into `/opt/tennis-connect` (`.env` untouched),
   then `scripts/deploy.sh` starts the db, backs up, pulls the arm64 image,
   applies migrations, starts the stack, and smokes `https://<domain>/healthz`.

`scripts/deploy.sh` brings the `db` service up before running the backup, so
the fresh-host first deploy needs no manual SSH/compose step. Caddy obtains a
Let's Encrypt certificate once DNS points at the VM and 80/443 are open.

## Notes / limits

- Terraform state lives where you run it (Cloud Shell home persists per
  region); keep `terraform.tfvars` and state out of git.
- A1 capacity failures are normal on Always Free; retry across ADs.
- Add an external uptime ping to `/healthz` to avoid idle reclamation.
- Backups: cron `scripts/backup.sh` (already documented in `docs/deploy.md`);
  copy `./backups` off-box to Oracle Object Storage (20 GB Always Free) for
  real disaster recovery.
