package provider

import (
	"fmt"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Runs with the configuration token when there is one: that is how pipelines use this resource.
func TestAccKMSKeyResource(t *testing.T) {
	if token := os.Getenv("VAULTIC_TEST_CONFIG_TOKEN"); token != "" {
		t.Setenv("VAULTIC_TOKEN", token)
	}
	ws, name := testWorkspace(), fmt.Sprintf("tf-%d", time.Now().UnixNano())
	config := func(keyType, extra string) string {
		return fmt.Sprintf(`
resource "vaultic_kms_key" "k" {
  workspace = %q
  name      = %q
  type      = %q
  %s
}
`, ws, name, keyType, extra)
	}
	const addr = "vaultic_kms_key.k"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("ed25519", "rotation_days = 90\n  rotation_trigger = \"1\""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "current_version", "1"),
					resource.TestCheckResourceAttr(addr, "enabled", "true"),
					resource.TestMatchResourceAttr(addr, "public_key_pem", regexp.MustCompile("BEGIN PUBLIC KEY")),
				),
			},
			{
				Config: config("ed25519", "description = \"d\"\n  log_uses = true\n  rotation_trigger = \"2\""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "current_version", "2"),
					resource.TestCheckNoResourceAttr(addr, "rotation_days"),
				),
			},
			{Config: config("aes-256-gcm", ""), ExpectError: regexp.MustCompile("can't change its type")},
			{
				ResourceName:                         addr,
				ImportState:                          true,
				ImportStateId:                        ws + "/" + name,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "name",
				ImportStateVerifyIgnore:              []string{"rotation_trigger"},
			},
			{
				Config: config("ed25519", "enabled = false"),
				Check:  resource.TestCheckResourceAttr(addr, "enabled", "false"),
			},
		},
	})
}
