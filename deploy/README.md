# deploy

Deployment templates and P0 infrastructure-as-code home (`docs/superpowers/plans/2026-11-12-phased-roadmap.md`, phase 9; spec §5, §11; [ADR-0051](../docs/adr/ADR-0051-console-m5-enterprise-hardening-and-boardhub.md)).

Present:
- `console-api/`: multi-stage distroless non-root `Dockerfile` and HTTP/2 unbuffered streaming `nginx-console.conf` template for `cmd/console-api` and `web/console/`.
- `idp/`: not-live Keycloak and OpenBao operator templates for a future HTTPS issuer and key store ([ADR-0060](../docs/adr/ADR-0060-production-oidc-openbao-console-login.md)).

Planned for P0 hosts in Uganda:
- `ansible/`: the Ansible roles for every host and process;
- `quadlet/`: the Podman Quadlet units, one per process;
- `haproxy/`: HAProxy and keepalived configuration;
- `patroni/`: the Patroni and etcd configuration for PostgreSQL 18.

Constraints: data stays in Uganda (hard constraint 1); images are pinned by digest (spec §9); PostgreSQL stays at 18 until Patroni supports 19 (spec §13). Owner: the repository owner (`*` in `.github/CODEOWNERS`).

Where this sits in the reference architecture: [`docs/reference/repository-layout.md`](../docs/reference/repository-layout.md).
