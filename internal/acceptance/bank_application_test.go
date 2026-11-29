package acceptance

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// throwawayKey returns a freshly generated RSA key as PKCS#8 PEM and the SHA-256 of its public key (DER
// SubjectPublicKeyInfo, lower-case hex): the fingerprint Ledger reports. The key is made for this test and is no credential.
func throwawayKey(t *testing.T) (pemText, fingerprint string) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(pub)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), hex.EncodeToString(sum[:])
}

// TestBankApplicationResource runs ledger_bank_application against the pinned Ledger with its root token: create, in-place
// change, key replacement by version, rename, import by name and identifier, and the data source. The key is a throwaway
// generated here; it never reaches the state, and Ledger reports only its public-key fingerprint.
func TestBankApplicationResource(t *testing.T) {
	_, c := userFixture(t)
	key1, fp1 := throwawayKey(t)
	key2, fp2 := throwawayKey(t)
	const appID = "11111111-2222-3333-4444-555555555555"
	cfg := func(name, extra, key string, version int) string {
		return fmt.Sprintf(`
resource "ledger_bank_application" "main" {
  name                   = %q
  mode                   = "developer"
  environment            = "sandbox"
  app_id                 = %q
  private_key_wo         = %q
  private_key_wo_version = %d
%s}
data "ledger_bank_applications" "all" {
  depends_on = [ledger_bank_application.main]
}
`, name, appID, key, version, extra)
	}
	body := func(key string) string { // the base64 body, which must never be in state
		lines := strings.Split(strings.TrimSpace(key), "\n")
		return lines[1]
	}
	noKey := func(keys ...string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			dump := fmt.Sprintf("%#v", s)
			for _, k := range keys {
				if strings.Contains(dump, body(k)) {
					return fmt.Errorf("the state holds a private key")
				}
			}
			return nil
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{Config: cfg("acc-main", "", key1, 1), Check: resource.ComposeAggregateTestCheckFunc(
				noKey(key1),
				resource.TestCheckResourceAttrSet("ledger_bank_application.main", "id"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "source", "api"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "enabled", "true"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "mode", "developer"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "account_access", "linked_only"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "private_key_set", "true"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "private_key_state", "ok"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "public_key_sha256", fp1),
				resource.TestCheckNoResourceAttr("ledger_bank_application.main", "private_key_wo"),
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.#", "1"),
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.0.name", "acc-main"),
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.0.source", "api"),
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.0.public_key_sha256", fp1),
				noKey(key1),
			)},
			// A disabled application is still listed; the key and the identifier stay.
			{Config: cfg("acc-main", "  enabled = false\n", key1, 1), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_bank_application.main", "enabled", "false"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "public_key_sha256", fp1),
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.0.enabled", "false"),
			)},
			// Raising the version replaces the key.
			{Config: cfg("acc-main", "", key2, 2), Check: resource.ComposeAggregateTestCheckFunc(
				noKey(key1, key2),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "public_key_sha256", fp2),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "enabled", "true"),
			)},
			// A rename is in place (no connection records the application).
			{Config: cfg("acc-renamed", "", key2, 2), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_bank_application.main", "name", "acc-renamed"),
				func(*terraform.State) error {
					a, err := c.GetBankApplication(context.Background(), "acc-renamed")
					if err != nil {
						return err
					}
					if a.PublicKeySHA256 != fp2 || a.Source != "api" {
						return fmt.Errorf("Ledger holds %+v", a)
					}
					return nil
				},
			)},
			// Import by name, and by identifier; the key and its version are not read back.
			{Config: cfg("acc-renamed", "", key2, 2), ResourceName: "ledger_bank_application.main", ImportState: true, ImportStateId: "acc-renamed",
				ImportStateVerify: true, ImportStateVerifyIgnore: []string{"private_key_wo_version"}},
			{Config: cfg("acc-renamed", "", key2, 2), ResourceName: "ledger_bank_application.main", ImportState: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return s.RootModule().Resources["ledger_bank_application.main"].Primary.ID, nil
				},
				ImportStateVerify: true, ImportStateVerifyIgnore: []string{"private_key_wo_version"}},
			{Config: cfg("acc-renamed", "", key2, 2), ResourceName: "ledger_bank_application.main", ImportState: true, ImportStateId: "no-such-application",
				ExpectError: regexp.MustCompile(`No such bank application`)},
		},
	})
	// Destroy deleted the application and its stored key.
	if _, err := c.GetBankApplication(context.Background(), "acc-renamed"); err == nil {
		t.Errorf("destroy left the application behind")
	}
}
