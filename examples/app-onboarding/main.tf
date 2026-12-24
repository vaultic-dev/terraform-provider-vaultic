# Onboarding one application: its Vaultic project and environments, plus the trust rules
# that let its Kubernetes workload and its GitHub Actions CI fetch secrets with no static token.
#
# Run from a pipeline whose VAULTIC_TOKEN was minted from a rule with configuration access
# (see the provider README's "Authentication" section), or by hand with an admin's session.

terraform {
  required_providers {
    vaultic = {
      source = "vaultic-dev/vaultic"
    }
  }
}

provider "vaultic" {
  # endpoint / token come from VAULTIC_API_URL / VAULTIC_TOKEN
}

variable "workspace" {
  type    = string
  default = "acme"
}

variable "k8s_jwks_json" {
  type        = string
  description = "The cluster's JWKS (`kubectl get --raw /openid/v1/jwks`), pinned because this server can't reach the cluster's issuer."
}

# ---------- project + environments ----------

resource "vaultic_project" "billing" {
  workspace = var.workspace
  slug      = "billing-api"
  name      = "Billing API"

  # Destroying a project deletes every secret in it; a pipeline token can't do it anyway.
  lifecycle {
    prevent_destroy = true
  }
}

resource "vaultic_environment" "env" {
  for_each = toset(["staging", "production"])

  workspace = vaultic_project.billing.workspace
  project   = vaultic_project.billing.slug
  slug      = each.key
}

# ---------- Kubernetes workload identity ----------

resource "vaultic_workload_provider" "k3s" {
  workspace  = var.workspace
  name       = "k3s"
  kind       = "kubernetes"
  issuer_url = "https://kubernetes.default.svc.cluster.local"
  jwks_json  = var.k8s_jwks_json
}

# One rule per service account. The claims can't overlap, so evaluation order doesn't matter.
resource "vaultic_workload_rule" "billing_k8s" {
  for_each = vaultic_environment.env

  workspace   = var.workspace
  provider_id = vaultic_workload_provider.k3s.id
  name        = "billing-${each.key}"
  project     = vaultic_project.billing.slug
  environment = each.value.slug

  claims = [
    { claim = "sub", op = "eq", value = "system:serviceaccount:billing-${each.key}:billing-api" },
  ]
}

# ---------- GitHub Actions ----------

resource "vaultic_workload_provider" "github" {
  workspace = var.workspace
  name      = "github"
  kind      = "github_actions"
}

# These two overlap: a push to main matches both. The narrow write rule must be evaluated first
# (older), so the broad read rule is created after it and re-created whenever it is replaced.
resource "vaultic_workload_rule" "billing_deploy" {
  workspace   = var.workspace
  provider_id = vaultic_workload_provider.github.id
  name        = "billing-deploy-prod"
  project     = vaultic_project.billing.slug
  environment = vaultic_environment.env["production"].slug
  access      = "write"
  ttl_seconds = 600

  claims = [
    { claim = "repository", op = "eq", value = "acme/billing-api" },
    { claim = "ref", op = "eq", value = "refs/heads/main" },
    { claim = "environment", op = "eq", value = "production" },
  ]
}

resource "vaultic_workload_rule" "billing_ci" {
  workspace   = var.workspace
  provider_id = vaultic_workload_provider.github.id
  name        = "billing-ci-read"
  project     = vaultic_project.billing.slug
  environment = vaultic_environment.env["staging"].slug

  claims = [
    { claim = "repository", op = "eq", value = "acme/billing-api" },
  ]

  depends_on = [vaultic_workload_rule.billing_deploy]

  lifecycle {
    replace_triggered_by = [vaultic_workload_rule.billing_deploy]
  }
}

# What the operator / CI workflows reference as the provider.
output "k3s_provider_slug" {
  value = vaultic_workload_provider.k3s.slug
}

output "github_provider_slug" {
  value = vaultic_workload_provider.github.slug
}
