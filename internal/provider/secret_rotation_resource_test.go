package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// Needs a Team workspace. Only stores configs: nothing is rotated, so the credentials are fake.
func TestAccSecretRotationResource(t *testing.T) {
	ws := testWorkspace()
	project := testName("tf-rot")
	env := "dev"
	base := proxiedServiceBase(ws, project, env)

	openai := func(interval string) string {
		return base + fmt.Sprintf(`
resource "vaultic_secret_rotation" "r" {
  workspace         = %q
  project           = vaultic_project.p.slug
  environment       = vaultic_environment.e.slug
  key               = "OPENAI_API_KEY"
  rotation_provider = "openai-project-key"
  options           = { projectId = "proj_acc" }
  credentials       = { adminKey = "sk-admin-acc-fake" }
  interval_minutes  = %s
  auto_retire       = true
  grace_minutes     = 120
}
`, ws, interval)
	}
	webhook := func(ack string) string {
		return base + fmt.Sprintf(`
resource "vaultic_secret_rotation" "r" {
  workspace           = %q
  project             = vaultic_project.p.slug
  environment         = vaultic_environment.e.slug
  key                 = "OPENAI_API_KEY"
  rotation_provider   = "generic-webhook"
  options             = { endpoint = "https://example.com/rotate" }
  interval_minutes    = 1440
  acknowledge_cutover = %s
}
`, ws, ack)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: base}, // project + environment exist before secrets can
			{
				PreConfig: func() { putTestSecret(t, project, env, "OPENAI_API_KEY", "sk-acc-not-real") },
				Config:    openai("43200"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_secret_rotation.r", "id", fmt.Sprintf("%s/%s/%s/OPENAI_API_KEY", ws, project, env)),
					resource.TestCheckResourceAttr("vaultic_secret_rotation.r", "rotation_provider", "openai-project-key"),
					resource.TestCheckResourceAttr("vaultic_secret_rotation.r", "options.projectId", "proj_acc"),
					resource.TestCheckResourceAttr("vaultic_secret_rotation.r", "interval_minutes", "43200"),
					resource.TestCheckResourceAttr("vaultic_secret_rotation.r", "grace_minutes", "120"),
					resource.TestCheckResourceAttr("vaultic_secret_rotation.r", "auto_retire", "true"),
					resource.TestCheckResourceAttrSet("vaultic_secret_rotation.r", "next_run_at"),
				),
			},
			// Credentials are never returned: re-applying must not show a diff.
			{Config: openai("43200"), PlanOnly: true},
			{
				Config: openai("10080"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("vaultic_secret_rotation.r", plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr("vaultic_secret_rotation.r", "interval_minutes", "10080"),
			},
			{
				// A provider that may cut over can't be scheduled without acknowledgement.
				Config:      webhook("false"),
				ExpectError: regexp.MustCompile(`acknowledge`),
			},
			{
				Config: webhook("true"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_secret_rotation.r", "rotation_provider", "generic-webhook"),
					resource.TestCheckResourceAttr("vaultic_secret_rotation.r", "acknowledge_cutover", "true"),
				),
			},
			{
				ResourceName:                         "vaultic_secret_rotation.r",
				ImportState:                          true,
				ImportStateId:                        fmt.Sprintf("%s/%s/%s/OPENAI_API_KEY", ws, project, env),
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "id",
				ImportStateVerifyIgnore:              []string{"credentials", "acknowledge_cutover"},
			},
		},
	})
}
