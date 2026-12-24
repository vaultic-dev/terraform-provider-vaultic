package provider

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// testJWKS returns a one-key JWKS document, as `kubectl get --raw /openid/v1/jwks` would.
func testJWKS(t *testing.T, kid string) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	doc, err := json.Marshal(map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": kid,
		"n": b64(key.N.Bytes()),
		"e": b64(big.NewInt(int64(key.E)).Bytes()),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(doc)
}

func TestAccWorkloadProviderResource_github(t *testing.T) {
	ws := testWorkspace()
	name := testName("gh")

	config := func(audience string, disabled bool) string {
		return fmt.Sprintf(`
resource "vaultic_workload_provider" "test" {
  workspace = %q
  name      = %q
  kind      = "github_actions"
  audience  = %q
  disabled  = %t
}
`, ws, name, audience, disabled)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("vaultic", false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_workload_provider.test", "issuer_url", "https://token.actions.githubusercontent.com"),
					resource.TestCheckResourceAttr("vaultic_workload_provider.test", "slug", ws+"-"+name),
					resource.TestCheckResourceAttr("vaultic_workload_provider.test", "jwks_pinned", "false"),
					resource.TestCheckResourceAttr("vaultic_workload_provider.test", "disabled", "false"),
				),
			},
			{
				Config: config("vaultic-config", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("vaultic_workload_provider.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_workload_provider.test", "audience", "vaultic-config"),
					resource.TestCheckResourceAttr("vaultic_workload_provider.test", "disabled", "true"),
				),
			},
			{
				// import by the generated slug, not just the internal id
				ResourceName:      "vaultic_workload_provider.test",
				ImportState:       true,
				ImportStateId:     fmt.Sprintf("%s/%s-%s", ws, ws, name),
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccWorkloadProviderResource_kubernetesPinnedJWKS(t *testing.T) {
	ws := testWorkspace()
	name := testName("k3s")
	jwksA := testJWKS(t, "a")
	jwksB := testJWKS(t, "b")

	config := func(issuer, jwks string) string {
		return fmt.Sprintf(`
resource "vaultic_workload_provider" "test" {
  workspace  = %q
  name       = %q
  kind       = "kubernetes"
  issuer_url = %q
  jwks_json  = %q
}
`, ws, name, issuer, jwks)
	}

	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("https://kubernetes.default.svc.cluster.local", jwksA),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_workload_provider.test", "jwks_pinned", "true"),
					resource.TestCheckResourceAttrWith("vaultic_workload_provider.test", "id", func(v string) error { id = v; return nil }),
				),
			},
			{
				// Changing the issuer clears the server's key cache unless the JWKS is re-sent — the
				// provider re-sends it, so the provider stays pinned.
				Config: config("https://k3s.example.internal", jwksA),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_workload_provider.test", "issuer_url", "https://k3s.example.internal"),
					resource.TestCheckResourceAttr("vaultic_workload_provider.test", "jwks_pinned", "true"),
				),
			},
			{
				// key rotation
				Config: config("https://k3s.example.internal", jwksB),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_workload_provider.test", "jwks_pinned", "true"),
					resource.TestCheckResourceAttrWith("vaultic_workload_provider.test", "id", func(v string) error {
						if v != id {
							return fmt.Errorf("provider was replaced")
						}
						return nil
					}),
				),
			},
			{
				// Un-pinning outside Terraform shows up as drift on jwks_json.
				PreConfig: func() {
					if _, err := testClient().UpdateWorkloadProvider(ws, id, map[string]any{"jwksJson": nil}); err != nil {
						t.Fatal(err)
					}
				},
				Config:             config("https://k3s.example.internal", jwksB),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: config("https://k3s.example.internal", jwksB),
				Check:  resource.TestCheckResourceAttr("vaultic_workload_provider.test", "jwks_pinned", "true"),
			},
			{
				ResourceName:            "vaultic_workload_provider.test",
				ImportState:             true,
				ImportStateIdFunc:       func(*terraform.State) (string, error) { return ws + "/" + id, nil },
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"jwks_json"}, // write-only on the API
			},
		},
	})
}

func TestAccWorkloadProviderResource_validation(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "vaultic_workload_provider" "test" {
  workspace = %q
  name      = "bad"
  kind      = "circleci"
}
`, testWorkspace()),
				ExpectError: regexp.MustCompile(`value must be one of`),
			},
			{
				// kubernetes has no preset issuer: the server's 400 surfaces as a diagnostic
				Config: fmt.Sprintf(`
resource "vaultic_workload_provider" "test" {
  workspace = %q
  name      = %q
  kind      = "kubernetes"
}
`, testWorkspace(), testName("noissuer")),
				ExpectError: regexp.MustCompile(`(?s)issuerUrl.*required`),
			},
		},
	})
}

const ruleFixture = `
resource "vaultic_project" "app" {
  workspace = %[1]q
  slug      = %[2]q
}

resource "vaultic_environment" "prod" {
  workspace = vaultic_project.app.workspace
  project   = vaultic_project.app.slug
  slug      = "production"
}

resource "vaultic_workload_provider" "gh" {
  workspace = %[1]q
  name      = %[3]q
  kind      = "github_actions"
}
`

func TestAccWorkloadRuleResource(t *testing.T) {
	ws := testWorkspace()
	project := testName("tf-rules")
	providerName := testName("gh-rules")

	config := func(ttl int) string {
		return fmt.Sprintf(ruleFixture+`
# More specific rule first; depends_on makes it older, so it's evaluated first.
resource "vaultic_workload_rule" "deploy" {
  workspace   = %[1]q
  provider_id = vaultic_workload_provider.gh.id
  name        = "deploy-prod"
  project     = vaultic_project.app.slug
  environment = vaultic_environment.prod.slug
  access      = "write"
  ttl_seconds = %[4]d

  claims = [
    { claim = "repository", op = "eq", value = "acme/app" },
    { claim = "ref", op = "in", values = ["refs/heads/main", "refs/heads/release"] },
    { claim = "environment", op = "glob", value = "prod*" },
  ]
}

resource "vaultic_workload_rule" "ci" {
  workspace   = %[1]q
  provider_id = vaultic_workload_provider.gh.id
  name        = "ci-read"
  project     = vaultic_project.app.slug

  claims = [
    { claim = "repository", op = "eq", value = "acme/app" },
  ]

  depends_on = [vaultic_workload_rule.deploy]
}
`, ws, project, providerName, ttl)
	}

	var deployID string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config(600),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_workload_rule.deploy", "access", "write"),
					resource.TestCheckResourceAttr("vaultic_workload_rule.deploy", "ttl_seconds", "600"),
					resource.TestCheckResourceAttr("vaultic_workload_rule.deploy", "claims.#", "3"),
					resource.TestCheckResourceAttr("vaultic_workload_rule.deploy", "claims.1.values.#", "2"),
					resource.TestCheckResourceAttr("vaultic_workload_rule.ci", "access", "read"),
					resource.TestCheckResourceAttr("vaultic_workload_rule.ci", "secrets_access", "true"),
					resource.TestCheckResourceAttr("vaultic_workload_rule.ci", "config_access", "false"),
					resource.TestCheckResourceAttr("vaultic_workload_rule.ci", "ttl_seconds", "900"),
					resource.TestCheckNoResourceAttr("vaultic_workload_rule.ci", "environment"),
					resource.TestCheckResourceAttrWith("vaultic_workload_rule.deploy", "id", func(v string) error { deployID = v; return nil }),
					testCheckRuleOrder(ws, "vaultic_workload_provider.gh", "deploy-prod", "ci-read"),
				),
			},
			{
				// No update API: a change replaces the rule, which moves it to the end of the order.
				Config: config(1200),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("vaultic_workload_rule.deploy", plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_workload_rule.deploy", "ttl_seconds", "1200"),
					resource.TestCheckResourceAttrWith("vaultic_workload_rule.deploy", "id", func(v string) error {
						if v == deployID {
							return fmt.Errorf("expected the rule to be replaced")
						}
						return nil
					}),
					testCheckRuleOrder(ws, "vaultic_workload_provider.gh", "ci-read", "deploy-prod"),
				),
			},
			{
				// import by provider slug + rule name; scope slugs are resolved from the API's IDs
				ResourceName:      "vaultic_workload_rule.deploy",
				ImportState:       true,
				ImportStateId:     fmt.Sprintf("%s/%s-%s/deploy-prod", ws, ws, providerName),
				ImportStateVerify: true,
			},
			{
				ResourceName: "vaultic_workload_rule.ci",
				ImportState:  true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs := s.RootModule().Resources["vaultic_workload_rule.ci"]
					return fmt.Sprintf("%s/%s/%s", ws, rs.Primary.Attributes["provider_id"], rs.Primary.ID), nil
				},
				ImportStateVerify: true,
			},
		},
	})
}

// testCheckRuleOrder asserts the provider's rules are evaluated in exactly this order.
func testCheckRuleOrder(ws, providerAddr string, names ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[providerAddr]
		if !ok {
			return fmt.Errorf("%s not in state", providerAddr)
		}
		rules, err := testClient().ListWorkloadRules(ws, rs.Primary.ID)
		if err != nil {
			return err
		}
		got := make([]string, len(rules))
		for i, r := range rules {
			got[i] = r.Name
		}
		if fmt.Sprint(got) != fmt.Sprint(names) {
			return fmt.Errorf("rule evaluation order: got %v, want %v", got, names)
		}
		return nil
	}
}

func TestAccWorkloadRuleResource_validation(t *testing.T) {
	ws := testWorkspace()
	base := fmt.Sprintf(`
resource "vaultic_workload_rule" "test" {
  workspace   = %q
  provider_id = "unused"
  name        = "bad"
  %%s
}
`, ws)
	cases := []struct {
		body string
		err  string
	}{
		{`claims = [{ claim = "ref", op = "in", value = "refs/heads/main" }]`, `op "in" takes a non-empty`},
		{`claims = [{ claim = "ref", op = "eq", values = ["a"] }]`, `op "eq" takes a non-empty`},
		{`claims = [{ claim = "ref", op = "regex", value = "x" }]`, `value must be one of`},
		{`claims = []`, `list must contain at least 1`},
		{"claims = [{ claim = \"ref\", op = \"eq\", value = \"a\" }]\n  environment = \"prod\"", `environment requires project`},
		{"claims = [{ claim = \"ref\", op = \"eq\", value = \"a\" }]\n  config_access = true\n  project = \"p\"", `config_access is workspace-wide`},
		{"claims = [{ claim = \"ref\", op = \"eq\", value = \"a\" }]\n  secrets_access = false", `Rule grants nothing`},
		{"claims = [{ claim = \"ref\", op = \"eq\", value = \"a\" }]\n  ttl_seconds = 7200", `between 60 and 3600`},
	}
	steps := make([]resource.TestStep, 0, len(cases))
	for _, c := range cases {
		steps = append(steps, resource.TestStep{
			Config:      fmt.Sprintf(base, c.body),
			ExpectError: regexp.MustCompile(regexp.QuoteMeta(c.err)),
			PlanOnly:    true,
		})
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    steps,
	})
}

// TestAccConfigToken runs the resources with a configuration-scoped token, as a CI pipeline
// would, and checks the server's guard rails surface as clear errors. Everything in the
// configuration goes through that token. Setup and cleanup that only a human admin may do
// (the scoped project, deleting what the token can't) use the admin session out of band.
//
// (A second, aliased provider block can't be used for that here: under the test harness every
// provider configuration shares one in-process provider server, so the last Configure wins.)
func TestAccConfigToken(t *testing.T) {
	configToken := os.Getenv("VAULTIC_TEST_CONFIG_TOKEN")
	if configToken == "" {
		t.Skip("VAULTIC_TEST_CONFIG_TOKEN not set")
	}
	ws := testWorkspace()
	project := testName("tf-cfg")
	providerName := testName("k8s-cfg")
	jwks := testJWKS(t, "cfg")
	admin := testClient()

	t.Cleanup(func() {
		_ = admin.DeleteProject(ws, project)
	})

	config := func(extra string) string {
		return fmt.Sprintf(`
provider "vaultic" {
  token = %[1]q
}

resource "vaultic_project" "app" {
  workspace = %[2]q
  slug      = %[3]q
}

resource "vaultic_environment" "prod" {
  workspace = vaultic_project.app.workspace
  project   = vaultic_project.app.slug
  slug      = "production"
}

resource "vaultic_workload_provider" "k8s" {
  workspace  = %[2]q
  name       = %[4]q
  kind       = "kubernetes"
  issuer_url = "https://k3s.example.internal"
  jwks_json  = %[5]q
}

resource "vaultic_workload_rule" "app" {
  workspace   = %[2]q
  provider_id = vaultic_workload_provider.k8s.id
  name        = "app-prod"
  project     = vaultic_project.app.slug
  environment = vaultic_environment.prod.slug
  claims      = [{ claim = "sub", op = "eq", value = "system:serviceaccount:app:app" }]
}
%[6]s
`, configToken, ws, project, providerName, jwks, extra)
	}

	// The token can't destroy the project/environment, so they're handed to the admin session
	// (deleted out of band, then dropped from state on refresh) before the final destroy.
	withoutProject := func() string {
		return fmt.Sprintf(`
provider "vaultic" {
  token = %[1]q
}

resource "vaultic_workload_provider" "k8s" {
  workspace  = %[2]q
  name       = %[3]q
  kind       = "kubernetes"
  issuer_url = "https://k3s.example.internal"
  jwks_json  = %[4]q
}
`, configToken, ws, providerName, jwks)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// projects, environments, providers and scoped rules: all allowed
				Config: config(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_workload_rule.app", "environment", "production"),
					resource.TestCheckResourceAttr("vaultic_workload_provider.k8s", "jwks_pinned", "true"),
					resource.TestCheckResourceAttr("vaultic_project.app", "name", project),
				),
			},
			{
				// it can never mint configuration access for itself
				Config: config(`
resource "vaultic_workload_rule" "escalate" {
  workspace      = vaultic_workload_provider.k8s.workspace
  provider_id    = vaultic_workload_provider.k8s.id
  name           = "escalate"
  config_access  = true
  secrets_access = false
  claims         = [{ claim = "sub", op = "glob", value = "*" }]
}
`),
				ExpectError: regexp.MustCompile(`Only a workspace admin can create a rule with configuration access`),
			},
			{
				// ...and can't delete projects or environments: removing them from config fails
				Config:      withoutProject(),
				ExpectError: regexp.MustCompile(`(?s)HTTP 40[13].*Error deleting Vaultic environment|(?s)Error deleting Vaultic environment.*HTTP 40[13]`),
			},
			{
				PreConfig: func() {
					if err := admin.DeleteEnvironment(ws, project, "production"); err != nil && !IsNotFound(err) {
						t.Fatal(err)
					}
					if err := admin.DeleteProject(ws, project); err != nil && !IsNotFound(err) {
						t.Fatal(err)
					}
				},
				Config: withoutProject(),
			},
		},
	})
}
