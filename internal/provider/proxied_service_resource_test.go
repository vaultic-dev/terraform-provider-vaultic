package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// putTestSecret creates a secret out of band (the provider has no secret resource by design).
func putTestSecret(t *testing.T, project, env, key, value string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"key": key, "value": value})
	url := fmt.Sprintf("%s/workspaces/%s/projects/%s/environments/%s/secrets", os.Getenv("VAULTIC_API_URL"), testWorkspace(), project, env)
	req, _ := http.NewRequest("POST", url, bytes.NewReader(body))
	req.Header.Set("content-type", "application/json")
	req.Header.Set("authorization", "Bearer "+os.Getenv("VAULTIC_TOKEN"))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("create secret %s: %v", key, err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		t.Fatalf("create secret %s: HTTP %d", key, res.StatusCode)
	}
}

func proxiedServiceBase(ws, project, env string) string {
	return fmt.Sprintf(`
resource "vaultic_project" "p" {
  workspace = %q
  slug      = %q
  name      = "Proxy acc"
}
resource "vaultic_environment" "e" {
  workspace = %q
  project   = vaultic_project.p.slug
  slug      = %q
  name      = "Dev"
}
`, ws, project, ws, env)
}

func TestAccProxiedServiceResource(t *testing.T) {
	ws := testWorkspace()
	project := testName("tf-px")
	env := "dev"
	name := testName("svc")
	base := proxiedServiceBase(ws, project, env)

	header := func(methods string) string {
		return base + fmt.Sprintf(`
resource "vaultic_proxied_service" "s" {
  workspace       = %q
  name            = %q
  project         = vaultic_project.p.slug
  environment     = vaultic_environment.e.slug
  secret_key      = "API_KEY"
  allowed_hosts   = ["api.example.com"]
  allowed_methods = %s
  allowed_paths   = ["/v1/**"]
  injection_type  = "header"
  header_name     = "Authorization"
  header_template = "Bearer {{value}}"
}
`, ws, name, methods)
	}

	oauth := base + fmt.Sprintf(`
resource "vaultic_proxied_service" "s" {
  workspace      = %q
  name           = %q
  project        = vaultic_project.p.slug
  environment    = vaultic_environment.e.slug
  secret_key     = "API_KEY"
  allowed_hosts  = ["api.example.com", "auth.example.com"]
  injection_type = "oauth2"
  token_url      = "https://auth.example.com/oauth/token"
  client_id_key  = "CLIENT_ID"
  oauth_scope    = "read"
}
`, ws, name)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: base}, // project + environment exist before secrets can
			{
				PreConfig: func() {
					putTestSecret(t, project, env, "API_KEY", "acc-secret-value")
					putTestSecret(t, project, env, "CLIENT_ID", "acc-client-id")
				},
				Config: header(`["GET"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_proxied_service.s", "name", name),
					resource.TestCheckResourceAttr("vaultic_proxied_service.s", "injection_type", "header"),
					resource.TestCheckResourceAttr("vaultic_proxied_service.s", "allowed_methods.#", "1"),
					resource.TestCheckResourceAttr("vaultic_proxied_service.s", "scrub_response", "true"),
					resource.TestCheckResourceAttrSet("vaultic_proxied_service.s", "id"),
				),
			},
			{
				// Methods are tunable in place; it must not replace (that would drop agent grants).
				Config: header(`["GET", "POST"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("vaultic_proxied_service.s", plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr("vaultic_proxied_service.s", "allowed_methods.#", "2"),
			},
			{
				// Changing the injection retargets the credential: replace, not update.
				Config: oauth,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("vaultic_proxied_service.s", plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vaultic_proxied_service.s", "injection_type", "oauth2"),
					resource.TestCheckResourceAttr("vaultic_proxied_service.s", "token_url", "https://auth.example.com/oauth/token"),
					resource.TestCheckResourceAttr("vaultic_proxied_service.s", "client_id_key", "CLIENT_ID"),
					resource.TestCheckResourceAttr("vaultic_proxied_service.s", "oauth_scope", "read"),
				),
			},
			{
				// Re-applying the same config is a no-op (state round-trips the oauth fields).
				Config:   oauth,
				PlanOnly: true,
			},
		},
	})
}

func TestAccProxiedServiceResource_oauthTokenHostMustBeAllowed(t *testing.T) {
	ws := testWorkspace()
	project := testName("tf-px")
	base := proxiedServiceBase(ws, project, "dev")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: base},
			{
				PreConfig: func() {
					putTestSecret(t, project, "dev", "API_KEY", "v")
					putTestSecret(t, project, "dev", "CLIENT_ID", "v")
				},
				Config: base + fmt.Sprintf(`
resource "vaultic_proxied_service" "s" {
  workspace      = %q
  name           = %q
  project        = vaultic_project.p.slug
  environment    = vaultic_environment.e.slug
  secret_key     = "API_KEY"
  allowed_hosts  = ["api.example.com"]
  injection_type = "oauth2"
  token_url      = "https://evil.example.net/token"
  client_id_key  = "CLIENT_ID"
}
`, ws, testName("svc")),
				ExpectError: regexp.MustCompile(`allowedHosts`),
			},
		},
	})
}

// adminAPI performs an out-of-band call with the admin session token.
func adminAPI(t *testing.T, method, path string, payload any) {
	t.Helper()
	var rdr *bytes.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, os.Getenv("VAULTIC_API_URL")+path, rdr)
	req.Header.Set("content-type", "application/json")
	req.Header.Set("authorization", "Bearer "+os.Getenv("VAULTIC_TOKEN"))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && method != "DELETE" {
		t.Fatalf("%s %s: HTTP %d", method, path, res.StatusCode)
	}
}

// A configuration token (what a Terraform pipeline holds) may manage services and tune methods/paths,
// but not retarget one: changing hosts needs an admin. The project/environment/secret are set up and
// torn down out of band because a config token can't delete environments (by design), and the test
// harness shares one provider server across aliases, so the token can't be scoped to one resource.
func TestAccProxiedServiceResource_configToken(t *testing.T) {
	cfgToken := os.Getenv("VAULTIC_TEST_CONFIG_TOKEN")
	if cfgToken == "" {
		t.Skip("VAULTIC_TEST_CONFIG_TOKEN not set")
	}
	ws := testWorkspace()
	project := testName("tf-px")
	name := testName("svc")
	adminAPI(t, "POST", fmt.Sprintf("/workspaces/%s/projects", ws), map[string]string{"slug": project, "name": "cfg token"})
	t.Cleanup(func() { adminAPI(t, "DELETE", fmt.Sprintf("/workspaces/%s/projects/%s", ws, project), nil) })
	putTestSecret(t, project, "development", "API_KEY", "v")
	provider := fmt.Sprintf("provider \"vaultic\" {\n  token = %q\n}\n", cfgToken)

	svc := func(hosts, methods string) string {
		return provider + fmt.Sprintf(`
resource "vaultic_proxied_service" "s" {
  workspace       = %q
  name            = %q
  project         = %q
  environment     = "development"
  secret_key      = "API_KEY"
  allowed_hosts   = %s
  allowed_methods = %s
  injection_type  = "query"
  query_param     = "api_key"
}
`, ws, name, project, hosts, methods)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: svc(`["api.example.com"]`, `["GET"]`),
				Check:  resource.TestCheckResourceAttr("vaultic_proxied_service.s", "injection_type", "query"),
			},
			{
				Config: svc(`["api.example.com"]`, `["GET", "PUT"]`),
				Check:  resource.TestCheckResourceAttr("vaultic_proxied_service.s", "allowed_methods.#", "2"),
			},
			{
				Config:      svc(`["api.example.com", "elsewhere.example.com"]`, `["GET", "PUT"]`),
				ExpectError: regexp.MustCompile(`(?i)admin|forbidden|not allowed|permission`),
			},
		},
	})
}
