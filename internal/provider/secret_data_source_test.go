package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccSecretDataSource(t *testing.T) {
	ws := testWorkspace()
	project := testName("tf-secret")
	admin := testClient()

	config := func(key string) string {
		return fmt.Sprintf(`
resource "vaultic_project" "app" {
  workspace = %q
  slug      = %q
}

resource "vaultic_environment" "prod" {
  workspace = vaultic_project.app.workspace
  project   = vaultic_project.app.slug
  slug      = "production"
}

data "vaultic_secret" "db" {
  workspace   = vaultic_environment.prod.workspace
  project     = vaultic_environment.prod.project
  environment = vaultic_environment.prod.slug
  key         = %q
}
`, ws, project, key)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// create the project/environment first, then the secret out of band
				Config:      config("DATABASE_URL"),
				ExpectError: regexp.MustCompile(`HTTP 404`),
			},
			{
				PreConfig: func() {
					path := esc("workspaces", ws, "projects", project, "environments", "production", "secrets")
					if err := admin.do(http.MethodPost, path, map[string]any{"key": "DATABASE_URL", "value": "postgres://db"}, nil); err != nil {
						t.Fatal(err)
					}
				},
				Config: config("DATABASE_URL"),
				Check:  resource.TestCheckResourceAttr("data.vaultic_secret.db", "value", "postgres://db"),
			},
		},
	})
}
