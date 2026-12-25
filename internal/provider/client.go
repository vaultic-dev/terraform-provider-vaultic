package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Client is a small HTTP client for the Vaultic API calls this provider needs. It deliberately
// doesn't try to be a general-purpose Vaultic SDK — the structs below
// mirror only the fields used here.
type Client struct {
	Endpoint   string
	Token      string
	HTTPClient *http.Client
}

// APIError is a non-2xx response from the Vaultic API.
type APIError struct {
	StatusCode int
	Method     string
	Path       string
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("vaultic returned HTTP %d for %s %s: %s", e.StatusCode, e.Method, e.Path, e.Message)
}

// IsNotFound reports whether err is a Vaultic 404 — how Read detects a resource deleted outside
// Terraform and drops it from state.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound
}

type apiError struct {
	Error string `json:"error"`
}

// esc builds a URL path from segments, escaping each one.
func esc(segments ...string) string {
	parts := make([]string, len(segments))
	for i, s := range segments {
		parts[i] = url.PathEscape(s)
	}
	return "/" + strings.Join(parts, "/")
}

// folderQuery is the `?path=` naming the folder a secret is in, or "" for the root folder.
func folderQuery(folder string) string {
	if folder == "" || folder == "/" {
		return ""
	}
	return "?" + url.Values{"path": {folder}}.Encode()
}

// do sends one request. `body` (if non-nil) is JSON-encoded; a 2xx response body is decoded
// into `out` (if non-nil).
func (c *Client) do(method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding request body: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}

	req, err := http.NewRequest(method, strings.TrimRight(c.Endpoint, "/")+path, reader)
	if err != nil {
		return fmt.Errorf("building request: %w", err)
	}
	req.Header.Set("authorization", "Bearer "+c.Token)
	req.Header.Set("x-vaultic-source", "api")
	if body != nil {
		req.Header.Set("content-type", "application/json")
	}

	res, err := c.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("calling vaultic at %s: %w", c.Endpoint, err)
	}
	defer res.Body.Close()

	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return fmt.Errorf("reading vaultic response: %w", err)
	}

	if res.StatusCode < 200 || res.StatusCode > 299 {
		var parsed apiError
		_ = json.Unmarshal(raw, &parsed)
		msg := parsed.Error
		if msg == "" {
			msg = string(raw)
		}
		return &APIError{StatusCode: res.StatusCode, Method: method, Path: path, Message: msg}
	}

	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decoding vaultic response: %w", err)
		}
	}
	return nil
}

// ---------- Secrets ----------

type revealedSecret struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// GetSecret fetches a secret's fully-resolved value (inheritance fall-through, then
// `${...}` reference interpolation — the same resolution `vaultic secrets get --reveal` and
// `vaultic export` use) via POST .../secrets/:key/reveal.
func (c *Client) GetSecret(workspace, project, environment, folder, key string) (string, error) {
	var secret revealedSecret
	path := esc("workspaces", workspace, "projects", project, "environments", environment, "secrets", key, "reveal") + folderQuery(folder)
	if err := c.do(http.MethodPost, path, nil, &secret); err != nil {
		return "", err
	}
	return secret.Value, nil
}

// ---------- Projects ----------

type Project struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	CreatedAt   string `json:"createdAt"`
}

func (c *Client) CreateProject(workspace, slug, name string) (*Project, error) {
	body := map[string]any{
		"slug": slug,
		// Environments are declared one by one with vaultic_environment, so the project starts
		// empty rather than with the workspace's default list.
		"seedDefaultEnvironments": false,
	}
	if name != "" {
		body["name"] = name
	}
	var p Project
	if err := c.do(http.MethodPost, esc("workspaces", workspace, "projects"), body, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func (c *Client) GetProject(workspace, slug string) (*Project, error) {
	var p Project
	if err := c.do(http.MethodGet, esc("workspaces", workspace, "projects", slug), nil, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func (c *Client) ListProjects(workspace string) ([]Project, error) {
	var ps []Project
	if err := c.do(http.MethodGet, esc("workspaces", workspace, "projects"), nil, &ps); err != nil {
		return nil, err
	}
	return ps, nil
}

func (c *Client) UpdateProject(workspace, slug, name string) (*Project, error) {
	var p Project
	if err := c.do(http.MethodPatch, esc("workspaces", workspace, "projects", slug), map[string]any{"name": name}, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func (c *Client) DeleteProject(workspace, slug string) error {
	return c.do(http.MethodDelete, esc("workspaces", workspace, "projects", slug), nil, nil)
}

// ---------- Environments ----------

type Environment struct {
	ID        string  `json:"id"`
	ProjectID string  `json:"projectId"`
	Slug      string  `json:"slug"`
	Name      string  `json:"name"`
	ParentID  *string `json:"parentId"`
	CreatedAt string  `json:"createdAt"`
}

func (c *Client) CreateEnvironment(workspace, project, slug, name string) (*Environment, error) {
	// Always a base environment (a board column): sandbox forks are short-lived, per-person
	// copies, not something declared as infrastructure.
	body := map[string]any{"slug": slug, "isBase": true}
	if name != "" {
		body["name"] = name
	}
	var e Environment
	if err := c.do(http.MethodPost, esc("workspaces", workspace, "projects", project, "environments"), body, &e); err != nil {
		return nil, err
	}
	return &e, nil
}

func (c *Client) ListEnvironments(workspace, project string) ([]Environment, error) {
	var es []Environment
	if err := c.do(http.MethodGet, esc("workspaces", workspace, "projects", project, "environments"), nil, &es); err != nil {
		return nil, err
	}
	return es, nil
}

// UpdateEnvironment renames an environment in place. `slug` is the current slug; an empty or
// unchanged `newSlug` and an empty `name` leave that field alone.
func (c *Client) UpdateEnvironment(workspace, project, slug, newSlug, name string) (*Environment, error) {
	body := map[string]any{}
	if newSlug != "" && newSlug != slug {
		body["slug"] = newSlug
	}
	if name != "" {
		body["name"] = name
	}
	var e Environment
	if err := c.do(http.MethodPatch, esc("workspaces", workspace, "projects", project, "environments", slug), body, &e); err != nil {
		return nil, err
	}
	return &e, nil
}

func (c *Client) DeleteEnvironment(workspace, project, slug string) error {
	return c.do(http.MethodDelete, esc("workspaces", workspace, "projects", project, "environments", slug), nil, nil)
}

// ---------- Folders ----------

type Folder struct {
	Path                 string  `json:"path"`
	Description          *string `json:"description"`
	OwnerEnvironmentSlug string  `json:"ownerEnvironmentSlug"`
	Inherited            bool    `json:"inherited"`
}

func foldersPath(workspace, project, environment string) string {
	return esc("workspaces", workspace, "projects", project, "environments", environment, "folders")
}

func (c *Client) CreateFolder(workspace, project, environment string, body map[string]any) (*Folder, error) {
	var f Folder
	if err := c.do(http.MethodPost, foldersPath(workspace, project, environment), body, &f); err != nil {
		return nil, err
	}
	return &f, nil
}

// GetFolder returns the environment's own folder at path, or nil when it has none there. A folder
// it only inherits doesn't count: that one belongs to the parent environment.
func (c *Client) GetFolder(workspace, project, environment, path string) (*Folder, error) {
	var folders []Folder
	if err := c.do(http.MethodGet, foldersPath(workspace, project, environment)+"?recursive=true", nil, &folders); err != nil {
		return nil, err
	}
	for i := range folders {
		if folders[i].Path == path && !folders[i].Inherited {
			return &folders[i], nil
		}
	}
	return nil, nil
}

func (c *Client) UpdateFolder(workspace, project, environment string, body map[string]any) (*Folder, error) {
	var f Folder
	if err := c.do(http.MethodPatch, foldersPath(workspace, project, environment), body, &f); err != nil {
		return nil, err
	}
	return &f, nil
}

func (c *Client) DeleteFolder(workspace, project, environment, path string) error {
	return c.do(http.MethodDelete, foldersPath(workspace, project, environment)+folderQuery(path), nil, nil)
}

// ---------- Workload identity providers ----------

type WorkloadProvider struct {
	ID          string  `json:"id"`
	WorkspaceID string  `json:"workspaceId"`
	Slug        string  `json:"slug"`
	Name        string  `json:"name"`
	Kind        string  `json:"kind"`
	IssuerURL   string  `json:"issuerUrl"`
	Audience    string  `json:"audience"`
	JwksURI     *string `json:"jwksUri"`
	JwksPinned  bool    `json:"jwksPinned"`
	DisabledAt  *string `json:"disabledAt"`
	CreatedAt   string  `json:"createdAt"`
}

func (c *Client) CreateWorkloadProvider(workspace string, body map[string]any) (*WorkloadProvider, error) {
	var p WorkloadProvider
	if err := c.do(http.MethodPost, esc("workspaces", workspace, "workload-providers"), body, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func (c *Client) ListWorkloadProviders(workspace string) ([]WorkloadProvider, error) {
	var ps []WorkloadProvider
	if err := c.do(http.MethodGet, esc("workspaces", workspace, "workload-providers"), nil, &ps); err != nil {
		return nil, err
	}
	return ps, nil
}

// GetWorkloadProvider finds a provider by id or slug. The API has no single-provider GET, so
// this filters the list; a miss is reported as a 404 APIError so callers can use IsNotFound.
func (c *Client) GetWorkloadProvider(workspace, idOrSlug string) (*WorkloadProvider, error) {
	ps, err := c.ListWorkloadProviders(workspace)
	if err != nil {
		return nil, err
	}
	for i := range ps {
		if ps[i].ID == idOrSlug || ps[i].Slug == idOrSlug {
			return &ps[i], nil
		}
	}
	return nil, &APIError{
		StatusCode: http.StatusNotFound,
		Method:     http.MethodGet,
		Path:       esc("workspaces", workspace, "workload-providers"),
		Message:    fmt.Sprintf("workload identity provider %q not found", idOrSlug),
	}
}

func (c *Client) UpdateWorkloadProvider(workspace, id string, body map[string]any) (*WorkloadProvider, error) {
	var p WorkloadProvider
	if err := c.do(http.MethodPatch, esc("workspaces", workspace, "workload-providers", id), body, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func (c *Client) DeleteWorkloadProvider(workspace, id string) error {
	return c.do(http.MethodDelete, esc("workspaces", workspace, "workload-providers", id), nil, nil)
}

// ---------- Workload trust rules ----------

// ClaimPredicate's `value` is a string for eq/glob and a list of strings for `in`.
type ClaimPredicate struct {
	Claim string          `json:"claim"`
	Op    string          `json:"op"`
	Value json.RawMessage `json:"value"`
}

type WorkloadRule struct {
	ID                 string           `json:"id"`
	ProviderID         string           `json:"providerId"`
	Name               string           `json:"name"`
	Claims             []ClaimPredicate `json:"claims"`
	ProjectID          *string          `json:"projectId"`
	EnvironmentID      *string          `json:"environmentId"`
	FolderPath         *string          `json:"folderPath"`
	Access             string           `json:"access"`
	SecretsAccess      bool             `json:"secretsAccess"`
	CertificatesAccess bool             `json:"certificatesAccess"`
	ConfigAccess       bool             `json:"configAccess"`
	KMSScopes          []string         `json:"kmsScopes"`
	TTLSeconds         int64            `json:"ttlSeconds"`
	CreatedAt          string           `json:"createdAt"`
}

func (c *Client) CreateWorkloadRule(workspace, providerID string, body map[string]any) (*WorkloadRule, error) {
	var r WorkloadRule
	if err := c.do(http.MethodPost, esc("workspaces", workspace, "workload-providers", providerID, "rules"), body, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// ListWorkloadRules returns a provider's rules in evaluation order (oldest first).
func (c *Client) ListWorkloadRules(workspace, providerID string) ([]WorkloadRule, error) {
	var rs []WorkloadRule
	if err := c.do(http.MethodGet, esc("workspaces", workspace, "workload-providers", providerID, "rules"), nil, &rs); err != nil {
		return nil, err
	}
	return rs, nil
}

func (c *Client) DeleteWorkloadRule(workspace, providerID, ruleID string) error {
	return c.do(http.MethodDelete, esc("workspaces", workspace, "workload-providers", providerID, "rules", ruleID), nil, nil)
}

// ---------- Proxied services (secretless agent proxy) ----------

// ProxyInjection mirrors the API's discriminated `injection` object; only the fields relevant to
// `Type` are populated.
type ProxyInjection struct {
	Type        string `json:"type"`
	Name        string `json:"name,omitempty"`
	Template    string `json:"template,omitempty"`
	UsernameKey string `json:"usernameKey,omitempty"`
	Param       string `json:"param,omitempty"`
	TokenURL    string `json:"tokenUrl,omitempty"`
	ClientIDKey string `json:"clientIdKey,omitempty"`
	Scope       string `json:"scope,omitempty"`

	// type "dynamic": the service's secret_key names a dynamic secret.
	Headers    []ProxyDynamicHeader `json:"headers,omitempty"`
	Basic      *ProxyDynamicBasic   `json:"basic,omitempty"`
	TTLSeconds int64                `json:"ttlSeconds,omitempty"`
}

type ProxyDynamicHeader struct {
	Name     string `json:"name"`
	Template string `json:"template"`
}

type ProxyDynamicBasic struct {
	UsernameField string `json:"usernameField"`
	PasswordField string `json:"passwordField"`
}

// ProxiedService is configuration only — the API never returns the secret value.
type ProxiedService struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	SecretKey        string         `json:"secretKey"`
	AllowedHosts     []string       `json:"allowedHosts"`
	AllowedMethods   []string       `json:"allowedMethods"`
	AllowedPaths     []string       `json:"allowedPaths"`
	Injection        ProxyInjection `json:"injection"`
	ScrubResponse    bool           `json:"scrubResponse"`
	MaxResponseBytes int64          `json:"maxResponseBytes"`
	ViaGateway       bool           `json:"viaGateway"`
	DisabledAt       *string        `json:"disabledAt"`
	CreatedAt        string         `json:"createdAt"`
}

func (c *Client) CreateProxiedService(workspace string, body map[string]any) (*ProxiedService, error) {
	var s ProxiedService
	if err := c.do(http.MethodPost, esc("workspaces", workspace, "proxied-services"), body, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (c *Client) GetProxiedService(workspace, name string) (*ProxiedService, error) {
	var s ProxiedService
	if err := c.do(http.MethodGet, esc("workspaces", workspace, "proxied-services", name), nil, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (c *Client) UpdateProxiedService(workspace, name string, body map[string]any) (*ProxiedService, error) {
	var s ProxiedService
	if err := c.do(http.MethodPatch, esc("workspaces", workspace, "proxied-services", name), body, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (c *Client) DeleteProxiedService(workspace, name string) error {
	return c.do(http.MethodDelete, esc("workspaces", workspace, "proxied-services", name), nil, nil)
}

// ---------- custom roles ----------

// CustomRole is a named permission set. Assigning it to members/grants stays a human action.
type CustomRole struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description *string  `json:"description"`
	Scope       string   `json:"scope"`
	Permissions []string `json:"permissions"`
	UsageCount  int64    `json:"usageCount"`
}

func (c *Client) CreateCustomRole(workspace string, body map[string]any) (*CustomRole, error) {
	var r CustomRole
	if err := c.do(http.MethodPost, esc("workspaces", workspace, "roles"), body, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *Client) GetCustomRole(workspace, id string) (*CustomRole, error) {
	var r CustomRole
	if err := c.do(http.MethodGet, esc("workspaces", workspace, "roles", id), nil, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *Client) ListCustomRoles(workspace string) ([]CustomRole, error) {
	var out []CustomRole
	if err := c.do(http.MethodGet, esc("workspaces", workspace, "roles"), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) UpdateCustomRole(workspace, id string, body map[string]any) (*CustomRole, error) {
	var r CustomRole
	if err := c.do(http.MethodPatch, esc("workspaces", workspace, "roles", id), body, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *Client) DeleteCustomRole(workspace, id string) error {
	return c.do(http.MethodDelete, esc("workspaces", workspace, "roles", id), nil, nil)
}

// ---------- audit log streams ----------

// AuditStreamFilter limits which audit events a stream sends.
type AuditStreamFilter struct {
	Actions    []string `json:"actions"`
	ProjectIDs []string `json:"projectIds"`
	Sources    []string `json:"sources"`
}

// AuditStreamPrivacy controls the personal data in each event.
type AuditStreamPrivacy struct {
	IP             string `json:"ip"`
	ActorEmail     bool   `json:"actorEmail"`
	WorkloadClaims bool   `json:"workloadClaims"`
}

// AuditStream is an audit log stream. Credentials are write-only and never returned.
type AuditStream struct {
	ID            string             `json:"id"`
	Name          string             `json:"name"`
	Kind          string             `json:"kind"`
	Config        map[string]any     `json:"config"`
	Filter        *AuditStreamFilter `json:"filter"`
	Privacy       AuditStreamPrivacy `json:"privacy"`
	ExternalID    *string            `json:"externalId"`
	Status        string             `json:"status"`
	SigningSecret *string            `json:"signingSecret"`
}

func (c *Client) CreateAuditStream(workspace string, body map[string]any) (*AuditStream, error) {
	var s AuditStream
	if err := c.do(http.MethodPost, esc("workspaces", workspace, "audit-streams"), body, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (c *Client) GetAuditStream(workspace, id string) (*AuditStream, error) {
	var s AuditStream
	if err := c.do(http.MethodGet, esc("workspaces", workspace, "audit-streams", id), nil, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (c *Client) ListAuditStreams(workspace string) ([]AuditStream, error) {
	var out []AuditStream
	if err := c.do(http.MethodGet, esc("workspaces", workspace, "audit-streams"), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) UpdateAuditStream(workspace, id string, body map[string]any) (*AuditStream, error) {
	var s AuditStream
	if err := c.do(http.MethodPatch, esc("workspaces", workspace, "audit-streams", id), body, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (c *Client) DeleteAuditStream(workspace, id string) error {
	return c.do(http.MethodDelete, esc("workspaces", workspace, "audit-streams", id), nil, nil)
}

// ---------- Rotation configs ----------

// RotationConfig is how one secret is rotated.
// Credential options are write-only: only their names come back, in SecretOptionsSet.
type RotationConfig struct {
	Key                   string            `json:"key"`
	Provider              string            `json:"provider"`
	Options               map[string]string `json:"options"`
	SecretOptionsSet      []string          `json:"secretOptionsSet"`
	IntervalMinutes       *int64            `json:"intervalMinutes"`
	GraceMinutes          int64             `json:"graceMinutes"`
	AutoRetire            bool              `json:"autoRetire"`
	CutoverAcknowledgedAt *string           `json:"cutoverAcknowledgedAt"`
	NextRunAt             *string           `json:"nextRunAt"`
	RetireAt              *string           `json:"retireAt"`
	LastRunAt             *string           `json:"lastRunAt"`
	LastStatus            *string           `json:"lastStatus"`
	LastError             *string           `json:"lastError"`
}

func rotationConfigPath(workspace, project, environment, folder, key string) string {
	return esc("workspaces", workspace, "projects", project, "environments", environment, "secrets", key, "rotation-config") + folderQuery(folder)
}

func (c *Client) GetRotationConfig(workspace, project, environment, folder, key string) (*RotationConfig, error) {
	var out RotationConfig
	if err := c.do(http.MethodGet, rotationConfigPath(workspace, project, environment, folder, key), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PutRotationConfig(workspace, project, environment, folder, key string, body map[string]any) (*RotationConfig, error) {
	var out RotationConfig
	if err := c.do(http.MethodPut, rotationConfigPath(workspace, project, environment, folder, key), body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteRotationConfig(workspace, project, environment, folder, key string) error {
	return c.do(http.MethodDelete, rotationConfigPath(workspace, project, environment, folder, key), nil, nil)
}

// ---------- Workspace encryption key ----------

type EncryptionIdentity struct {
	WorkspaceID     string  `json:"workspaceId"`
	AWSPrincipalARN *string `json:"awsPrincipalArn"`
	ExternalID      *string `json:"externalId"`
	Issuer          *string `json:"issuer"`
	Subject         string  `json:"subject"`
	KMIPClientCert  *string `json:"kmipClientCert"`
	KMIPClientCSR   *string `json:"kmipClientCsr"`
}

type WorkspaceEncryption struct {
	Provider      string             `json:"provider"`
	Status        string             `json:"status"`
	ExternalKeyID *string            `json:"externalKeyId"`
	Settings      map[string]string  `json:"settings"`
	Identity      EncryptionIdentity `json:"identity"`
}

func (c *Client) encryption(method, workspace, action string, body any) (*WorkspaceEncryption, error) {
	path := esc("workspaces", workspace, "encryption")
	if action != "" {
		path += "/" + action
	}
	var out WorkspaceEncryption
	if err := c.do(method, path, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetEncryption(workspace string) (*WorkspaceEncryption, error) {
	return c.encryption(http.MethodGet, workspace, "", nil)
}

// SetupEncryption is idempotent: it returns the same identity every time.
func (c *Client) SetupEncryption(workspace string) (*WorkspaceEncryption, error) {
	return c.encryption(http.MethodPost, workspace, "setup", nil)
}

func (c *Client) PutEncryption(workspace string, body map[string]any) (*WorkspaceEncryption, error) {
	return c.encryption(http.MethodPut, workspace, "", body)
}

func (c *Client) RotateEncryption(workspace string) (*WorkspaceEncryption, error) {
	return c.encryption(http.MethodPost, workspace, "rotate", nil)
}

func (c *Client) DisableEncryption(workspace string) error {
	_, err := c.encryption(http.MethodDelete, workspace, "", nil)
	return err
}

// ---------- KMS keys ----------

type KMSKeyVersion struct {
	Version      int64   `json:"version"`
	PublicKeyPEM *string `json:"publicKeyPem"`
}

type KMSKey struct {
	Name           string          `json:"name"`
	Type           string          `json:"type"`
	Description    *string         `json:"description"`
	State          string          `json:"state"`
	CurrentVersion int64           `json:"currentVersion"`
	MinVersion     int64           `json:"minVersion"`
	RotationDays   *int64          `json:"rotationDays"`
	LogUses        bool            `json:"logUses"`
	Versions       []KMSKeyVersion `json:"versions"`
}

func (c *Client) kmsKey(method, workspace string, segments []string, body any) (*KMSKey, error) {
	var out KMSKey
	if err := c.do(method, esc(append([]string{"workspaces", workspace, "kms", "keys"}, segments...)...), body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateKMSKey(workspace string, body map[string]any) (*KMSKey, error) {
	return c.kmsKey(http.MethodPost, workspace, nil, body)
}

func (c *Client) GetKMSKey(workspace, name string) (*KMSKey, error) {
	return c.kmsKey(http.MethodGet, workspace, []string{name}, nil)
}

func (c *Client) UpdateKMSKey(workspace, name string, body map[string]any) (*KMSKey, error) {
	return c.kmsKey(http.MethodPatch, workspace, []string{name}, body)
}

func (c *Client) RotateKMSKey(workspace, name string) (*KMSKey, error) {
	return c.kmsKey(http.MethodPost, workspace, []string{name, "rotate"}, nil)
}
