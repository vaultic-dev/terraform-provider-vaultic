terraform {
  required_providers {
    vaultic = {
      source = "vaultic-dev/vaultic"
    }
  }
}

provider "vaultic" {
  # Both can also come from env vars: VAULTIC_API_URL / VAULTIC_TOKEN
  endpoint = "http://localhost:4000"
  token    = var.vaultic_token
}

variable "vaultic_token" {
  type        = string
  description = "A Vaultic service token (read scope is enough) — create one with `vaultic tokens create tf --read-only`."
  sensitive   = true
}

data "vaultic_secret" "database_url" {
  workspace   = "acme"
  project     = "backend-api"
  environment = "production"
  key         = "DATABASE_URL"
}

# Example: wire the resolved secret into another resource/provider instead of printing it.
# output "database_url" is intentionally omitted from this example — outputs land in
# terraform.tfstate in plaintext, so treat a secret's value the same way you'd treat any other
# sensitive Terraform output (state encryption / a remote backend with access control).
