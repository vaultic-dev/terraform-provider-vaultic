package provider

import (
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func roleConfig(ws, name, perms string) string {
	return fmt.Sprintf(`
resource "vaultic_role" "r" {
  workspace   = %q
  name        = %q
  description = "acc"
  permissions = %s
}
`, ws, name, perms)
}

func TestAccRoleResource(t *testing.T) {
	ws := testWorkspace()
	name := testName("Auditor")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: roleConfig(ws, name, `["secrets.read_metadata"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_role.r", "name", name),
					resource.TestCheckResourceAttr("vaultic_role.r", "scope", "project"),
					resource.TestCheckResourceAttr("vaultic_role.r", "permissions.#", "1"),
					resource.TestCheckResourceAttrSet("vaultic_role.r", "id"),
				),
			},
			{
				// The server adds secrets.read_metadata for secrets.reveal: no perpetual diff.
				Config: roleConfig(ws, name, `["secrets.reveal"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("vaultic_role.r", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_role.r", "permissions.#", "1"),
					resource.TestCheckResourceAttr("vaultic_role.r", "effective_permissions.#", "2"),
				),
			},
			{Config: roleConfig(ws, name, `["secrets.reveal"]`), PlanOnly: true},
			{
				ResourceName:            "vaultic_role.r",
				ImportState:             true,
				ImportStateId:           ws + "/" + name,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"permissions"},
			},
		},
	})
}

func TestAccRoleResource_configTokenCannotCreateOwnerOnly(t *testing.T) {
	cfgToken := os.Getenv("VAULTIC_TEST_CONFIG_TOKEN")
	if cfgToken == "" {
		t.Skip("VAULTIC_TEST_CONFIG_TOKEN not set")
	}
	ws := testWorkspace()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "vaultic" {
  token = %q
}

resource "vaultic_role" "r" {
  workspace   = %q
  name        = %q
  scope       = "workspace"
  permissions = ["sso.manage"]
}
`, cfgToken, ws, testName("SSO")),
				ExpectError: regexp.MustCompile(`(?i)only an owner`),
			},
		},
	})
}
