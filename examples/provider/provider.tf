terraform {
  required_providers {
    vaultic = {
      source = "vaultic-dev/vaultic"
    }
  }
}

provider "vaultic" {
  endpoint = "https://vaultic.dev/api" # or VAULTIC_API_URL
  # token comes from VAULTIC_TOKEN
}

resource "vaultic_project" "app" {
  workspace = "acme"
  slug      = "billing-api"

  # Destroying a project deletes every secret in it.
  lifecycle {
    prevent_destroy = true
  }
}
