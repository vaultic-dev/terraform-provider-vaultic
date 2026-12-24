package provider

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// configureClient pulls the *Client the provider's Configure built out of ProviderData. It
// returns nil (without an error) during the early validation pass when ProviderData isn't set
// yet, which the framework expects resources to tolerate.
func configureClient(req resource.ConfigureRequest, diags *diag.Diagnostics) *Client {
	if req.ProviderData == nil {
		return nil
	}
	client, ok := req.ProviderData.(*Client)
	if !ok {
		diags.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *provider.Client, got: %T. Please report this issue.", req.ProviderData),
		)
		return nil
	}
	return client
}

// splitImportID splits a slash-separated import ID into exactly `n` non-empty parts.
func splitImportID(id string, n int, format string, diags *diag.Diagnostics) []string {
	parts := strings.Split(id, "/")
	if len(parts) != n {
		diags.AddError("Invalid import ID", fmt.Sprintf("Expected an import ID of the form %q, got %q.", format, id))
		return nil
	}
	for _, p := range parts {
		if p == "" {
			diags.AddError("Invalid import ID", fmt.Sprintf("Expected an import ID of the form %q, got %q.", format, id))
			return nil
		}
	}
	return parts
}

// stringOrNull maps an API's nullable string to a Terraform string.
func stringOrNull(s *string) types.String {
	if s == nil {
		return types.StringNull()
	}
	return types.StringValue(*s)
}

// apiErrorDiag adds a diagnostic for a failed API call, with a hint for the 403 a token without
// configuration access (or a configuration token on a human-only operation) gets.
func apiErrorDiag(diags *diag.Diagnostics, summary string, err error) {
	detail := err.Error()
	if apiErr, ok := err.(*APIError); ok && apiErr.StatusCode == 403 {
		detail += "\n\nManaging Vaultic configuration needs a token with configuration access (`configAccess`) or a " +
			"workspace admin's session. Deleting projects and environments, and changing the trust rule that mints " +
			"configuration tokens, are human-admin-only by design — see the provider README's \"Authentication\" section."
	}
	diags.AddError(summary, detail)
}

// folderPathValidator accepts only the spelling the server stores. It folds upper case, which
// Terraform would report as an inconsistent result after apply.
func folderPathValidator() validator.String {
	return stringvalidator.RegexMatches(regexp.MustCompile(`^(/[a-z0-9][a-z0-9_-]{0,62}){1,10}$`),
		`must be a folder path like "/db" or "/services/billing": lower-case letters, digits, "-" and "_", at most 10 levels`)
}
