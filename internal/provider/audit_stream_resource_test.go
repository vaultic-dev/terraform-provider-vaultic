package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// Needs a Team workspace. The destination host must resolve publicly (the server refuses
// internal addresses); nothing has to listen there, since delivery runs in the background.
func auditStreamConfig(ws, name, paused string) string {
	return fmt.Sprintf(`
resource "vaultic_audit_stream" "s" {
  workspace      = %q
  name           = %q
  kind           = "splunk-hec"
  config         = { url = "https://example.com:8088", index = "security" }
  credentials    = { token = "acc-token" }
  filter_actions = ["secret."]
  ip             = "hash"
  paused         = %s
}
`, ws, name, paused)
}

func TestAccAuditStreamResource(t *testing.T) {
	ws := testWorkspace()
	name := testName("Stream")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: auditStreamConfig(ws, name, "false"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_audit_stream.s", "kind", "splunk-hec"),
					resource.TestCheckResourceAttr("vaultic_audit_stream.s", "config.index", "security"),
					resource.TestCheckResourceAttr("vaultic_audit_stream.s", "filter_actions.#", "1"),
					resource.TestCheckResourceAttr("vaultic_audit_stream.s", "ip", "hash"),
					resource.TestCheckResourceAttr("vaultic_audit_stream.s", "actor_email", "true"),
					resource.TestCheckResourceAttrSet("vaultic_audit_stream.s", "id"),
				),
			},
			// Server defaults (sourcetype, source) are not echoed into config: no perpetual diff.
			{Config: auditStreamConfig(ws, name, "false"), PlanOnly: true},
			{
				Config: auditStreamConfig(ws, name, "true"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("vaultic_audit_stream.s", plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr("vaultic_audit_stream.s", "status", "paused"),
			},
			{
				ResourceName:            "vaultic_audit_stream.s",
				ImportState:             true,
				ImportStateId:           ws + "/" + name,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"credentials", "config", "start_from"},
			},
		},
	})
}
