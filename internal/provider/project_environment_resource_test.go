package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccProjectResource(t *testing.T) {
	ws := testWorkspace()
	slug := testName("tf-proj")

	config := func(name string) string {
		return fmt.Sprintf(`
resource "vaultic_project" "test" {
  workspace = %q
  slug      = %q
  name      = %q
}
`, ws, slug, name)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("Test Project"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_project.test", "slug", slug),
					resource.TestCheckResourceAttr("vaultic_project.test", "name", "Test Project"),
					resource.TestCheckResourceAttrSet("vaultic_project.test", "id"),
				),
			},
			{
				// Renaming is an in-place update, never a replace (a replace would delete every secret).
				Config: config("Renamed Project"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("vaultic_project.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.TestCheckResourceAttr("vaultic_project.test", "name", "Renamed Project"),
			},
			{
				ResourceName:      "vaultic_project.test",
				ImportState:       true,
				ImportStateId:     ws + "/" + slug,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccProjectResource_startsWithoutEnvironments(t *testing.T) {
	ws := testWorkspace()
	slug := testName("tf-empty")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "vaultic_project" "test" {
  workspace = %q
  slug      = %q
}
`, ws, slug),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_project.test", "name", slug),
					func(*terraform.State) error {
						envs, err := testClient().ListEnvironments(ws, slug)
						if err != nil {
							return err
						}
						if len(envs) != 0 {
							return fmt.Errorf("expected a project with no environments, got %d", len(envs))
						}
						return nil
					},
				),
			},
		},
	})
}

func TestAccEnvironmentResource(t *testing.T) {
	ws := testWorkspace()
	project := testName("tf-envs")

	config := func(slug, name string) string {
		return fmt.Sprintf(`
resource "vaultic_project" "test" {
  workspace = %q
  slug      = %q
}

resource "vaultic_environment" "test" {
  workspace = vaultic_project.test.workspace
  project   = vaultic_project.test.slug
  slug      = %q
  name      = %q
}
`, ws, project, slug, name)
	}

	var envID string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("staging", "Staging"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_environment.test", "slug", "staging"),
					resource.TestCheckResourceAttr("vaultic_environment.test", "name", "Staging"),
					resource.TestCheckResourceAttrWith("vaultic_environment.test", "id", func(v string) error {
						envID = v
						return nil
					}),
				),
			},
			{
				// A slug change renames in place: same environment ID, secrets kept.
				Config: config("preprod", "Pre-production"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("vaultic_environment.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_environment.test", "slug", "preprod"),
					resource.TestCheckResourceAttr("vaultic_environment.test", "name", "Pre-production"),
					resource.TestCheckResourceAttrWith("vaultic_environment.test", "id", func(v string) error {
						if v != envID {
							return fmt.Errorf("environment was replaced: id %s -> %s", envID, v)
						}
						return nil
					}),
				),
			},
			{
				ResourceName:      "vaultic_environment.test",
				ImportState:       true,
				ImportStateId:     fmt.Sprintf("%s/%s/preprod", ws, project),
				ImportStateVerify: true,
			},
			{
				ResourceName:  "vaultic_environment.test",
				ImportState:   true,
				ImportStateId: "only/two",
				ExpectError:   regexp.MustCompile("Invalid import ID"),
			},
		},
	})
}
