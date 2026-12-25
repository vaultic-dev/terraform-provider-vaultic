# terraform-provider-vaultic

A Terraform/OpenTofu provider for Vaultic ([vaultic.dev](https://vaultic.dev)). It manages Vaultic
**configuration** as code and reads secret **values** as data sources:

| Type | Name | What it is |
|---|---|---|
| resource | `vaultic_project` | a project (workspace + slug + name) |
| resource | `vaultic_environment` | a base environment (board column) in a project |
| resource | `vaultic_folder` | a folder inside an environment |
| resource | `vaultic_workload_provider` | a workload identity provider: a trusted OIDC issuer (GitHub Actions, Kubernetes, GitLab CI, generic OIDC) |
| resource | `vaultic_workload_rule` | a trust rule on a provider: claim predicates → scoped, short-lived Vaultic token |
| resource | `vaultic_proxied_service` | an API agents may call through Vaultic without seeing its credential (secretless agent proxy) |
| resource | `vaultic_role` | a custom role: a named permission set (Team plan) |
| resource | `vaultic_audit_stream` | streams the audit log to a SIEM or storage (Team plan) |
| resource | `vaultic_secret_rotation` | a secret's stored rotation config: provider, options, schedule (Team plan) |
| data source | `vaultic_secret` | one secret's fully-resolved value |

Secret values are read-only on purpose. Vaultic is their source of truth, and a resource would
copy every value into Terraform state on each apply.

Built with the [Terraform Plugin Framework](https://developer.hashicorp.com/terraform/plugin/framework).

## Install

```hcl
terraform {
  required_providers {
    vaultic = {
      source = "vaultic-dev/vaultic"
    }
  }
}
```

Set the endpoint to your server, `https://vaultic.dev/api` for the hosted service.

## Authentication

The provider sends `token` (or `VAULTIC_TOKEN`) as a bearer token to `endpoint` (or
`VAULTIC_API_URL`, default `http://localhost:4000`).

| Use | Token |
|---|---|
| `vaultic_secret` only | a read-scoped service token (`vaultic tokens create tf --read-only`) or a workload-identity token |
| resources, from CI (**recommended**) | a token with **configuration access**, minted per run through workload identity federation: no static secret anywhere |
| resources, by hand | a workspace admin's session token |

Configuration access (`configAccess`) is a narrow scope on trust rules (and service tokens). It
covers creating and renaming projects and base environments, and managing workload providers
and rules, custom roles, audit streams, and creating, rotating and disabling KMS keys. It does not cover members, tokens, billing, policies or SSO. It cannot delete
projects or environments, and it can never create, delete or re-root a rule that itself grants
configuration access. A read-only config token can `plan`; a write one can `apply`. See the
[documentation](https://vaultic.dev/docs/integrations/terraform/).

### Bootstrapping a pipeline (once, by a human admin)

In the web UI (Workload Identity):

1. Add a provider dedicated to the pipeline: kind *GitHub Actions*, audience `vaultic-config`.
   Its own audience keeps its rules separate from the workloads' rules.
2. Add a rule `infra-apply`: `repository eq <owner>/<infra-repo>` + `ref eq refs/heads/main`,
   access *Write*, **Configuration** on, Secrets Management off, short TTL. Create it **before**
   the next rule, so it is evaluated first.
3. Add a rule `infra-plan`: `repository eq <owner>/<infra-repo>`, access *Read*,
   **Configuration** on, Secrets Management off.

Then, in the pipeline (GitHub Actions; the job needs `permissions: id-token: write`):

```bash
OIDC=$(curl -sS -H "Authorization: bearer $ACTIONS_ID_TOKEN_REQUEST_TOKEN" \
  "$ACTIONS_ID_TOKEN_REQUEST_URL&audience=vaultic-config" | jq -r .value)
VAULTIC_TOKEN=$(curl -sS -X POST "$VAULTIC_API_URL/auth/workload" -H 'content-type: application/json' \
  -d "$(jq -nc --arg p "$VAULTIC_CONFIG_PROVIDER_SLUG" --arg t "$OIDC" '{provider:$p,token:$t}')" | jq -r .token)
echo "::add-mask::$VAULTIC_TOKEN"
export VAULTIC_TOKEN
tofu plan   # or apply on main
```

Keep that provider and its two rules out of Terraform. They are the trust root, and the
pipeline token is not allowed to delete or change them anyway.

## Resources

### `vaultic_project`

```hcl
resource "vaultic_project" "app" {
  workspace = "acme"
  slug      = "billing-api"
  name      = "Billing API" # optional, defaults to slug, updated in place

  lifecycle { prevent_destroy = true } # destroying a project deletes its secrets
}
```

- The project is created with **no** environments (`seedDefaultEnvironments: false`), not the
  workspace's default list. Declare each one with `vaultic_environment`.
- Changing `slug` or `workspace` replaces the project.
- Destroy is human-admin-only. A pipeline token gets a 403.
- Import: `tofu import vaultic_project.app acme/billing-api`

### `vaultic_environment`

```hcl
resource "vaultic_environment" "prod" {
  workspace = vaultic_project.app.workspace
  project   = vaultic_project.app.slug
  slug      = "production"
}
```

- Always a base environment. Sandbox forks aren't infrastructure.
- `slug` and `name` change in place (a rename keeps the secrets). Changing `project` replaces it.
- Destroy soft-deletes the environment and its secrets into trash, and is human-admin-only. A
  soft-deleted slug can't be re-created until the trash is purged.
- Import: `tofu import vaultic_environment.prod acme/billing-api/production`

### `vaultic_folder`

```hcl
resource "vaultic_folder" "billing" {
  workspace   = vaultic_environment.prod.workspace
  project     = vaultic_environment.prod.project
  environment = vaultic_environment.prod.slug
  path        = "/services/billing"
  description = "Billing service"             # optional
}
```

- Needs a token with write access to the folder's secrets. Configuration access alone gets a 403.
- Changing `path` moves the folder with everything in it. Access grants, tokens and policies stay
  with the old path.
- Missing parent folders are created too, but not managed.
- Destroy removes the folder and its subfolders and moves their secrets to the trash.
- Import: `tofu import vaultic_folder.billing acme/billing-api/production/services/billing`

`vaultic_secret` and `vaultic_secret_rotation` take `path` for a secret inside a folder.

### `vaultic_workload_provider`

```hcl
resource "vaultic_workload_provider" "k3s" {
  workspace  = "acme"
  name       = "k3s-ovh"
  kind       = "kubernetes"                 # github_actions | kubernetes | gitlab_ci | generic_oidc
  issuer_url = "https://kubernetes.default.svc.cluster.local"
  audience   = "vaultic"                    # default
  jwks_json  = file("k3s-jwks.json")        # optional: pin keys for an issuer the server can't reach
  # jwks_uri = "https://…/jwks"             # optional: explicit JWKS endpoint instead of discovery
  # disabled = true
}

output "k3s_provider_slug" { value = vaultic_workload_provider.k3s.slug }
```

- `slug` (computed) is the globally-unique identifier workloads send to `POST /auth/workload`
  (the Kubernetes operator's provider reference). It is generated as `<workspace>-<name>` and
  suffixed on collision, and it keeps that value when `name` changes later.
- `issuer_url` defaults to the preset for `github_actions` and `gitlab_ci`. It is required for
  `kubernetes` and `generic_oidc`.
- `name`, `issuer_url`, `audience`, `jwks_uri`, `jwks_json` and `disabled` update in place.
  Changing `kind` or `workspace` replaces the provider, which deletes its rules.
- The API never returns `jwks_json`. Drift is detected only when the pin disappears
  (`jwks_pinned = false`), not when the keys are swapped outside Terraform.
- Import: `tofu import vaultic_workload_provider.k3s acme/<provider id or slug>`. After importing
  a pinned provider, set `jwks_json` in config. The next apply re-pins it.

### `vaultic_workload_rule`

```hcl
resource "vaultic_workload_rule" "billing_prod" {
  workspace   = "acme"
  provider_id = vaultic_workload_provider.k3s.id
  name        = "billing-prod"
  project     = vaultic_project.app.slug      # optional scope
  environment = vaultic_environment.prod.slug # optional, needs project
  # folder_path = "/services/billing"         # optional, needs environment (Team plan)
  access      = "read"                        # read | write (default read)
  ttl_seconds = 900                           # 60–3600 (default 900)
  # secrets_access = true  certificates_access = false  config_access = false
  # kms_scopes   = ["orders:encrypt"]         # KMS keys as key:operation

  claims = [
    { claim = "sub", op = "eq", value = "system:serviceaccount:billing:billing-api" },
    # { claim = "ref", op = "glob", value = "refs/heads/release-*" },
    # { claim = "environment", op = "in", values = ["prod", "prod-eu"] },
  ]
}
```

- Claim ops: `eq` (exact), `glob` (`*` = any run of characters except `/`, anchored at both ends),
  `in` (`values` list). Every predicate must match, and a missing or non-string claim never
  matches. 1–16 predicates.
- The API has no update for rules, so **every change replaces the rule**.
- `config_access = true` and `kms_scopes` can only be set with a human admin's session (see Authentication).
- Import: `tofu import vaultic_workload_rule.billing_prod acme/<provider id or slug>/<rule id or name>`

### `vaultic_proxied_service`

Config for the secretless agent proxy ([docs](https://vaultic.dev/docs/agent-proxy/)): agents call
the API *through* Vaultic, which injects the named secret and redacts it from the response. The
secret value never enters state. A new service is inert until a workspace admin grants it to an
agent (`vaultic agent grant`), and grants aren't managed here.

```hcl
resource "vaultic_proxied_service" "stripe" {
  workspace       = "acme"
  name            = "stripe"
  project         = vaultic_project.billing.slug
  environment     = "production"
  secret_key      = "STRIPE_KEY"
  allowed_hosts   = ["api.stripe.com"]
  allowed_methods = ["GET", "POST"]
  allowed_paths   = ["/v1/**"]

  injection_type  = "header"
  header_name     = "Authorization"
  header_template = "Bearer {{value}}"
}
```

- `injection_type` is `header`, `basic`, `query`, `oauth2` (`token_url`, `client_id_key`,
  `oauth_scope`; `secret_key` is the client secret and the token host must be in `allowed_hosts`)
  or `dynamic` (`secret_key` names a dynamic secret; `dynamic_header_name` +
  `dynamic_header_template` with `{{field}}` placeholders and/or `dynamic_basic_username_field` +
  `dynamic_basic_password_field`; optional `dynamic_ttl_seconds`).
- A configuration token can create and delete services and change `allowed_methods`,
  `allowed_paths`, `scrub_response`, `max_response_bytes` and `disabled`. Changing `allowed_hosts`
  needs a workspace admin's credentials; the secret, injection and `via_gateway` settings force
  replacement (which removes the service's agent grants). This keeps a config token from
  retargeting where an already-granted credential is sent.
- No import: the API reports project and environment as ids, not the slugs this resource needs.
- Requires the Team plan to create.

#### Rule ordering

`POST /auth/workload` tries a provider's rules **oldest first, and the first match wins**. The
token is minted from that one rule only, and later rules are not considered. In Terraform:

1. **Prefer rules that can't both match the same token.** Use one rule per service account,
   repository or branch, with claims that exclude each other. Then order doesn't matter, and
   that is the only setup where parallel creation and replacement are always safe.
2. When two rules must overlap (a narrow `write` rule for `main` and a broad `read` rule for the
   whole repository), the narrow one must be older. Chain it explicitly, because Terraform
   creates independent resources in parallel in no guaranteed order:

   ```hcl
   resource "vaultic_workload_rule" "broad_read" {
     # ...
     depends_on = [vaultic_workload_rule.main_write] # created after main_write, so evaluated after it
   }
   ```
3. **A replacement moves a rule to the end.** Replacing the narrow rule makes it newer than the
   broad one, and the broad rule then wins for `main` too. Re-create the dependents along with it.
   Exchanges that match these rules fail for the few seconds the replacement takes:

   ```hcl
   resource "vaultic_workload_rule" "broad_read" {
     # ...
     depends_on = [vaultic_workload_rule.main_write]
     lifecycle { replace_triggered_by = [vaultic_workload_rule.main_write] }
   }
   ```
4. Rules are evaluated per provider. Two separate providers (for example, distinct audiences)
   never compete.

`created_at` shows each rule's position. The web UI's rule list is in evaluation order.

### `vaultic_role`

A custom role: a named set of permissions. `project` roles (the default) are given on access
grants; `workspace` roles are given to developer and read-only members. Assigning a role to a
person stays a human action — the provider only defines roles.

```hcl
resource "vaultic_role" "auditor" {
  workspace   = "acme"
  name        = "Auditor"
  description = "Lists keys, never sees values"
  permissions = ["secrets.read_metadata"]
}
```

`permissions` keeps what you configured; `effective_permissions` adds the dependencies the server
fills in (e.g. `secrets.reveal` adds `secrets.read_metadata`). `scope` changes replace the role. A
configuration token may manage roles except ones holding an owner-only permission
(`members.manage`, `billing.manage`, `workspace.delete`, `sso.manage`). A role still assigned
can't be deleted. Import with `<workspace>/<role id or name>`.

### `vaultic_audit_stream`

Streams the workspace audit log to a SIEM or storage (Team plan, up to 5 streams). Kinds:
`https`, `splunk-hec`, `datadog`, `s3`, `syslog` (TLS), `azure-sentinel`, `sumo-logic`.

```hcl
resource "vaultic_audit_stream" "splunk" {
  workspace   = "acme"
  name        = "Splunk production"
  kind        = "splunk-hec"
  config      = { url = "https://splunk.example.com:8088", index = "security" }
  credentials = { token = var.hec_token }

  filter_actions = ["secret.", "member."]
  ip             = "hash"
}

resource "vaultic_audit_stream" "archive" {
  workspace = "acme"
  name      = "Archive"
  kind      = "s3"
  config    = { bucket = "acme-audit", region = "eu-west-1", auth = "role", roleArn = aws_iam_role.vaultic.arn }
}
```

`config` and `credentials` keys follow the API (camelCase); values are strings (`port` is sent as a
number). `credentials` are write-only — the server never returns them, so rotate them by changing
the value. For `s3` with `auth = "role"`, put `external_id` in the role's trust policy as
`sts:ExternalId`. For `https` without `credentials.hmacSecret`, `signing_secret` holds the generated
signing key. `start_from` (`now`, `earliest` or an RFC 3339 time) is only read at creation;
`paused` stops delivery without losing events. Humans need the owner role to manage streams; a
configuration token may manage them, and each new stream notifies the workspace owners.
`kind` and `workspace` changes replace the stream. Import with `<workspace>/<stream id or name>`
(then set `credentials` and apply once).

### `vaultic_secret_rotation`

How one secret is rotated: provider (`vaultic rotation-providers`), options and schedule. The
secret must already exist; its value is never read or written.

```hcl
resource "vaultic_secret_rotation" "github" {
  workspace         = "acme"
  project           = "backend-api"
  environment       = "production"
  key               = "GITHUB_TOKEN"
  rotation_provider = "github-app-installation-token"
  options           = { appId = "Iv23li...", installationId = "12345678" }
  credentials       = { privateKeyPem = file("app.private-key.pem") }
  interval_minutes  = 50
  auto_retire       = true
  grace_minutes     = 5
}
```

`options` and `credentials` keys follow the catalog (camelCase). `credentials` are write-only:
the server never returns them, so drift in them is invisible; a key removed from the map is
deleted on the server. `acknowledge_cutover = true` is required to schedule a provider that cuts
the old credential over. `next_run_at` and `last_status` are computed. Changing `workspace`,
`project`, `environment` or `key` replaces the resource. Import with
`<workspace>/<project>/<environment>/<key>` (then set `credentials` and apply once).

### `vaultic_kms_key`

A key that applications use through the API to encrypt or sign ([docs](https://vaultic.dev/docs/kms/)). Needs
the Team plan. The key material is never in state.

```hcl
resource "vaultic_kms_key" "orders" {
  workspace     = "acme"
  name          = "orders"      # can never be used again for another key
  type          = "aes-256-gcm" # or hmac-sha256, ed25519, ecdsa-p256, rsa-3072, rsa-4096
  rotation_days = 90            # optional
}
```

Destroying it only **disables** the key; `vaultic kms delete` deletes it. Changing `rotation_trigger` makes a new
version now. Import with `<workspace>/<name>`.

### `vaultic_encryption_setup` and `vaultic_encryption_key`

Protect a workspace with your own encryption key in AWS KMS, Google Cloud KMS, Azure Key Vault, Vault / OpenBao,
an HTTPS endpoint or a KMIP key manager ([docs](https://vaultic.dev/docs/customer-managed-keys/)). Needs the
Enterprise plan and a workspace **owner's** session token, so use a separate provider alias:

```hcl
provider "vaultic" {
  alias = "owner"
  token = var.vaultic_owner_token
}

resource "vaultic_encryption_setup" "this" {
  provider  = vaultic.owner
  workspace = "acme"
}

resource "vaultic_encryption_key" "this" {
  provider             = vaultic.owner
  workspace            = vaultic_encryption_setup.this.workspace
  kind                 = "hashicorp_vault"
  key_id               = "vaultic-workspace"
  settings             = { address = "https://vault.example.com:8200", role = "vaultic" }
  acknowledge_key_loss = true
  lifecycle { prevent_destroy = true }
}
```

`vaultic_encryption_setup` returns what your side must trust: `issuer` and `subject`, for AWS
`aws_principal_arn` and `external_id`, for KMIP `kmip_client_cert`. **If your key is deleted, the workspace's
secrets are lost for good.** Destroying `vaultic_encryption_key` hands the key back to Vaultic, and your key must
still work then. Changing `rotation_trigger` re-encrypts every value. Import both with `<workspace>`.

## Building locally

```bash
git clone https://github.com/vaultic-dev/terraform-provider-vaultic
cd terraform-provider-vaultic
go build -o terraform-provider-vaultic .
```

Requires the Go toolchain pinned in `go.mod`.

### Using a local build without a registry publish

`dev_overrides` points the provider address at a local binary directory. Create a CLI config file
(`~/.terraformrc` / `~/.tofurc`, or any file referenced by `TF_CLI_CONFIG_FILE`):

```hcl
provider_installation {
  dev_overrides {
    "vaultic-dev/vaultic" = "/absolute/path/to/terraform-provider-vaultic"
  }
  direct {}
}
```

Then run `plan`/`apply` directly in a directory using the provider (see `examples/`). Skip
`init`, because `dev_overrides` replaces it. A warning about development overrides is expected.

## Acceptance tests

The tests in `internal/provider/*_test.go` run real `plan`/`apply`/`import`/`destroy` cycles
against a running server. Without `TF_ACC=1` they're skipped.
**Only ever run them against a local, throwaway server.** They need a Vaultic server checkout,
which is not part of this repository.

```bash
# 1. a scratch database + server
docker run -d --name vaultic-test-pg -e POSTGRES_USER=vaultic -e POSTGRES_PASSWORD=vaultic \
  -e POSTGRES_DB=vaultic_test -p 127.0.0.1:5439:5432 postgres:16-alpine
cd <vaultic server checkout>
export DATABASE_URL="postgresql://vaultic:vaultic@localhost:5439/vaultic_test?schema=public"
npx prisma migrate deploy
PORT=4011 JWT_SECRET=local-only-secret KMS_DATA_DIR=/tmp/vaultic-test-kms RATE_LIMIT_DISABLED=true npx tsx src/index.ts &

# 2. a verified test user, a Team-plan workspace, a configuration token
cd <this repository>
VAULTIC_API_URL=http://localhost:4011 \
PSQL="docker exec -i vaultic-test-pg psql -U vaultic -d vaultic_test -v ON_ERROR_STOP=1" \
  ./scripts/testacc-bootstrap.sh > .testacc.env
set -a; . ./.testacc.env; set +a

# 3. run (Terraform, or OpenTofu as below)
TF_ACC=1 TF_ACC_TERRAFORM_PATH="$(command -v tofu)" TF_ACC_PROVIDER_HOST=registry.opentofu.org \
  go test ./internal/provider/ -v -count=1
```

`testacc-bootstrap.sh` refuses non-localhost URLs. It marks the test account verified and puts
the workspace on the Team plan directly in the database, which workload identity requires.

Coverage: create, in-place update, replace and import for every resource. Also: environment
rename keeps its ID; pinned-JWKS survives issuer changes and shows drift when un-pinned outside
Terraform; rule claim shapes (`eq`/`glob`/`in`), scope slug resolution, and evaluation order
before and after a replacement; schema validation errors; and a run entirely on a
configuration token. That last run checks that the token manages everything, but that deleting
an environment and minting a `config_access` rule both fail with clear errors.

## Project layout

```
main.go                                    provider server entrypoint
internal/provider/provider.go              provider schema + Configure (endpoint/token -> Client)
internal/provider/client.go                minimal HTTP client for the API calls used here
internal/provider/resource_helpers.go      shared resource plumbing (configure, import IDs, errors)
internal/provider/project_resource.go      vaultic_project
internal/provider/environment_resource.go  vaultic_environment
internal/provider/folder_resource.go       vaultic_folder
internal/provider/workload_provider_resource.go  vaultic_workload_provider
internal/provider/workload_rule_resource.go      vaultic_workload_rule
internal/provider/proxied_service_resource.go    vaultic_proxied_service
internal/provider/role_resource.go               vaultic_role
internal/provider/kms_key_resource.go            vaultic_kms_key
internal/provider/encryption_setup_resource.go   vaultic_encryption_setup
internal/provider/encryption_key_resource.go     vaultic_encryption_key
internal/provider/secret_data_source.go    vaultic_secret data source
internal/provider/*_test.go                acceptance tests
scripts/testacc-bootstrap.sh               local acceptance-test bootstrap
examples/                                  example configurations
```

## Notes

- `vaultic_secret.value` is `Sensitive`, so it's redacted from plan output, but it is stored in
  state in plaintext. Use an encrypted, access-controlled state backend.
- Not covered: compatibility testing across many Terraform/OpenTofu versions. The acceptance tests were run with OpenTofu 1.13.
