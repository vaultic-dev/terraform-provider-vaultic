package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func folderConfig(ws, project, body string) string {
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
`, ws, project) + body
}

func TestAccFolderResource(t *testing.T) {
	ws := testWorkspace()
	project := testName("tf-folders")
	admin := testClient()

	config := func(path, description string) string {
		return folderConfig(ws, project, fmt.Sprintf(`
resource "vaultic_folder" "db" {
  workspace   = vaultic_environment.prod.workspace
  project     = vaultic_environment.prod.project
  environment = vaultic_environment.prod.slug
  path        = %q
  %s
}
`, path, description))
	}
	withSecret := func(path string) string {
		return config(path, "") + `
data "vaultic_secret" "host" {
  workspace   = vaultic_folder.db.workspace
  project     = vaultic_folder.db.project
  environment = vaultic_folder.db.environment
  path        = vaultic_folder.db.path
  key         = "HOST"
}
`
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      config("/Db", ""),
				ExpectError: regexp.MustCompile(`must be a folder path`),
			},
			{
				Config: config("/services/db", `description = "Database"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_folder.db", "id", ws+"/"+project+"/production/services/db"),
					resource.TestCheckResourceAttr("vaultic_folder.db", "description", "Database"),
				),
			},
			{
				ResourceName:      "vaultic_folder.db",
				ImportState:       true,
				ImportStateId:     ws + "/" + project + "/production/services/db",
				ImportStateVerify: true,
			},
			{
				// Dropping the description clears it.
				Config: config("/services/db", ""),
				Check:  resource.TestCheckNoResourceAttr("vaultic_folder.db", "description"),
			},
			{
				// A path change moves the folder with its secrets instead of replacing it.
				PreConfig: func() {
					path := esc("workspaces", ws, "projects", project, "environments", "production", "secrets") + "?path=/services/db"
					if err := admin.do(http.MethodPost, path, map[string]any{"key": "HOST", "value": "db.internal"}, nil); err != nil {
						t.Fatal(err)
					}
				},
				Config: withSecret("/database"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("vaultic_folder.db", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_folder.db", "path", "/database"),
					resource.TestCheckResourceAttr("data.vaultic_secret.host", "value", "db.internal"),
					resource.TestCheckResourceAttr("data.vaultic_secret.host", "id", ws+"/"+project+"/production/database/HOST"),
				),
			},
			{
				// Deleted outside Terraform: planned for creation again.
				PreConfig: func() {
					if err := admin.DeleteFolder(ws, project, "production", "/database"); err != nil {
						t.Fatal(err)
					}
				},
				Config:             config("/database", ""),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestAccWorkloadRuleResource_folder(t *testing.T) {
	ws := testWorkspace()
	project := testName("tf-folder-rule")
	providerName := testName("gh-folder")

	config := func(scope string) string {
		return folderConfig(ws, project, fmt.Sprintf(`
resource "vaultic_workload_provider" "gh" {
  workspace = %[1]q
  name      = %[2]q
  kind      = "github_actions"
}

resource "vaultic_workload_rule" "billing" {
  workspace   = %[1]q
  provider_id = vaultic_workload_provider.gh.id
  name        = "billing"
  project     = vaultic_project.app.slug
  %[3]s

  claims = [{ claim = "repository", op = "eq", value = "acme/billing" }]
}
`, ws, providerName, scope))
	}
	full := "environment = vaultic_environment.prod.slug\n  folder_path = \"/services/billing\""

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      config(`folder_path = "/services/billing"`),
				ExpectError: regexp.MustCompile(`folder_path requires environment`),
			},
			{
				Config: config(full),
				Check:  resource.TestCheckResourceAttr("vaultic_workload_rule.billing", "folder_path", "/services/billing"),
			},
			{
				// The refreshed state matches the configuration.
				Config:   config(full),
				PlanOnly: true,
			},
		},
	})
}
