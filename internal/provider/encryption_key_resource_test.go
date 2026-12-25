package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// Needs an Enterprise workspace, and a Vault with a Transit key and a JWT role that trusts the
// server's OIDC issuer for this workspace. VAULTIC_TEST_VAULT_ADDR is that Vault; the key is
// "vaultic-workspace" and the role "vaultic".
func TestAccEncryptionKeyResource(t *testing.T) {
	address := os.Getenv("VAULTIC_TEST_VAULT_ADDR")
	if address == "" {
		t.Skip("VAULTIC_TEST_VAULT_ADDR is not set")
	}
	ws := testWorkspace()
	config := func(trigger string) string {
		return fmt.Sprintf(`
resource "vaultic_encryption_setup" "s" {
  workspace = %q
}
resource "vaultic_encryption_key" "k" {
  workspace            = vaultic_encryption_setup.s.workspace
  kind                 = "hashicorp_vault"
  key_id               = "vaultic-workspace"
  settings             = { address = %q, role = "vaultic" }
  acknowledge_key_loss = true
  rotation_trigger     = %q
}
`, ws, address, trigger)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_encryption_key.k", "status", "active"),
					resource.TestCheckResourceAttrSet("vaultic_encryption_setup.s", "subject"),
					resource.TestCheckResourceAttrSet("vaultic_encryption_setup.s", "external_id"),
				),
			},
			{Config: config("1"), PlanOnly: true},
			{
				Config: config("2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("vaultic_encryption_key.k", plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr("vaultic_encryption_key.k", "status", "active"),
			},
			{
				ResourceName:                         "vaultic_encryption_key.k",
				ImportState:                          true,
				ImportStateId:                        ws,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "workspace",
				ImportStateVerifyIgnore:              []string{"settings", "acknowledge_key_loss", "rotation_trigger"},
			},
		},
	})
}
