package provider

import (
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// Acceptance tests run real plan/apply/import/destroy cycles against a running Vaultic server.
// They need TF_ACC=1 plus the variables scripts/testacc-bootstrap.sh prints — see the README's
// "Acceptance tests" section. Never point them at a real deployment: they create and delete
// projects, environments, providers and rules.

var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"vaultic": providerserver.NewProtocol6WithError(New("test")()),
}

func testAccPreCheck(t *testing.T) {
	t.Helper()
	for _, v := range []string{"VAULTIC_API_URL", "VAULTIC_TOKEN", "VAULTIC_TEST_WORKSPACE"} {
		if os.Getenv(v) == "" {
			t.Fatalf("%s must be set for acceptance tests (see scripts/testacc-bootstrap.sh)", v)
		}
	}
}

// testClient talks to the same server as the provider under test, for out-of-band checks.
func testClient() *Client {
	return &Client{Endpoint: os.Getenv("VAULTIC_API_URL"), Token: os.Getenv("VAULTIC_TOKEN"), HTTPClient: &http.Client{}}
}

func testWorkspace() string {
	return os.Getenv("VAULTIC_TEST_WORKSPACE")
}

var rnd = rand.New(rand.NewSource(time.Now().UnixNano()))

// testName returns a slug-safe name unique to this run, so reruns against the same server don't
// collide with soft-deleted environments or leftovers from an aborted run.
func testName(prefix string) string {
	return fmt.Sprintf("%s-%06d", prefix, rnd.Intn(1_000_000))
}
