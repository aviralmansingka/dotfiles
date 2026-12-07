package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// SizeSpec is a server-side mapping from a logical size name to concrete
// provider parameters. Clients never supply instance types or disk sizes.
type SizeSpec struct {
	Name         string `json:"name"`
	InstanceType string `json:"instance_type"`
	DiskGB       int    `json:"disk_gb"`
}

// Profile is an approved host profile from config/profiles.yaml. It maps a
// logical profile name to a provider, allowed regions, allowed sizes, tags, and
// approved secret-bundle references. It holds references only, never values.
type Profile struct {
	Name        string              `json:"name"`
	DisplayName string              `json:"display_name"`
	Provider    Provider            `json:"provider"`
	Regions     []string            `json:"regions"`
	Sizes       map[string]SizeSpec `json:"sizes"`
	Tags        map[string]string   `json:"tags"`
	// SecretBundles maps an approved bundle name to a per-host path template.
	// The template contains exactly one {host} placeholder, and the rendered path
	// is derived from the host identity, so two hosts never share a path.
	SecretBundles SecretBundles `json:"secret_bundles"`
	// FlakeRef is the approved flake target for this profile. It is resolved
	// server-side; clients cannot supply or override it.
	FlakeRef string `json:"flake_ref"`
	// TailnetTag is the tailnet tag a host of this profile joins with. It is the
	// only source of a tag in the service: no client request carries one, and the
	// enrollment path fails closed when a profile declares none.
	TailnetTag string `json:"tailnet_tag"`
}

var (
	profileNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	regionPattern      = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]$`)
	// flakeRefPattern is an allow-list for approved flake targets, not the
	// host-name deny-list. A real target looks like
	// `git+https://github.com/owner/repo?rev=<sha>`, `github:owner/repo/<sha>`,
	// or a local `path:./nix#host`: letters, digits, `.`, `-`,
	// `_`, `~`, `:`, `/`, the URL-scheme characters `+ @ ? =`, and at most one `#`
	// attribute-path separator. It must start with a letter, digit, or `.` (so it
	// can never look like a CLI flag). Whitespace, newlines, `;` `$` backticks,
	// `|`, `&`, quotes, globs, and redirection cannot match the class at all, so
	// they fail by construction.
	flakeRefPattern = regexp.MustCompile(`^[A-Za-z0-9.][A-Za-z0-9._~:/@?=+-]*(#[A-Za-z0-9._+-]+(\.[A-Za-z0-9._+-]+)*)?$`)
)

// ValidateProfile rejects malformed profile definitions at configuration load
// time, so a profile cannot be half-approved at request time.
func ValidateProfile(p Profile) error {
	if !profileNamePattern.MatchString(p.Name) {
		return fmt.Errorf("profile %q: name must match %s", p.Name, profileNamePattern)
	}
	if p.Provider != ProviderAWS {
		return fmt.Errorf("profile %q: unsupported provider %q", p.Name, p.Provider)
	}
	if len(p.Regions) == 0 {
		return fmt.Errorf("profile %q: at least one region is required", p.Name)
	}
	for _, r := range p.Regions {
		if !regionPattern.MatchString(r) {
			return fmt.Errorf("profile %q: invalid region %q", p.Name, r)
		}
	}
	if len(p.Sizes) == 0 {
		return fmt.Errorf("profile %q: at least one size is required", p.Name)
	}
	for name, size := range p.Sizes {
		if size.Name == "" {
			size.Name = name
		}
		if !profileNamePattern.MatchString(name) {
			return fmt.Errorf("profile %q: invalid size name %q", p.Name, name)
		}
		if strings.TrimSpace(size.InstanceType) == "" || size.DiskGB <= 0 {
			return fmt.Errorf("profile %q: size %q needs instance_type and positive disk_gb", p.Name, name)
		}
		if strings.ContainsAny(size.InstanceType, hostNameForbidden) {
			return fmt.Errorf("profile %q: size %q has an unsafe instance type", p.Name, name)
		}
	}
	for k := range p.Tags {
		if strings.TrimSpace(k) == "" || strings.ContainsAny(k, hostNameForbidden) {
			return fmt.Errorf("profile %q: unsafe tag key %q", p.Name, k)
		}
	}
	for name, template := range p.SecretBundles {
		if err := validateSecretBundleTemplate(name, template); err != nil {
			return fmt.Errorf("profile %q: %w", p.Name, err)
		}
	}
	if err := validateFlakeRef(p.FlakeRef); err != nil {
		return fmt.Errorf("profile %q: %w", p.Name, err)
	}
	// A declared tag must be well formed here, so a typo fails at configuration
	// load time. An absent tag is allowed at load time and rejected at enrollment
	// time by ResolveTailnetTag, which is the step that would otherwise put a host
	// on the wrong policy.
	if p.TailnetTag != "" {
		if err := ValidateTailnetTag(p.TailnetTag); err != nil {
			return fmt.Errorf("profile %q: %w", p.Name, err)
		}
	}
	return nil
}

// validateFlakeRef accepts only allow-listed flake targets. hostNameForbidden is
// deliberately not consulted here: it bans `#`, `:`, and `/`, which every
// realistic flake reference contains. The allow-list keeps the guarantee the
// deny-list was reaching for (no shell metacharacters, no whitespace, no
// traversal) without rejecting the configuration an operator must ship.
func validateFlakeRef(ref string) error {
	if strings.TrimSpace(ref) == "" {
		return fmt.Errorf("flake_ref is required")
	}
	if strings.Contains(ref, "..") {
		return fmt.Errorf("unsafe flake_ref %q: path segments must not contain \"..\"", ref)
	}
	if !flakeRefPattern.MatchString(ref) {
		return fmt.Errorf("unsafe flake_ref %q: must be a flake target of [A-Za-z0-9._~:/@?=+#-] with at most one #", ref)
	}
	return nil
}

// remoteFlakeSchemePattern matches a fully qualified flake reference: a scheme
// Nix can fetch or locate without a working directory, then a location.
var remoteFlakeSchemePattern = regexp.MustCompile(`^(github|gitlab|sourcehut|git\+https|git\+ssh|git\+file|tarball\+https|tarball\+file|path|flake):`)

// remoteFlakeRevQueryPattern matches the `rev=` query parameter of a URL-shaped
// flake reference. The value runs to the next `&`, `#`, or the end.
var remoteFlakeRevQueryPattern = regexp.MustCompile(`[?&]rev=([^&#]*)`)

// remoteFlakeForgePattern matches the forge shorthands that name the revision as
// their final path segment: `github:owner/repo/<rev>`, `gitlab:owner/repo/<rev>`,
// `sourcehut:~owner/repo/<rev>`.
var remoteFlakeForgePattern = regexp.MustCompile(`^(github|gitlab|sourcehut):`)

// remoteFlakeRevPattern is the only revision a remote deploy accepts: an exact
// 40-character lowercase-hex commit id. A branch, a tag, an abbreviated rev, or
// `HEAD` can move, and the deploy records the revision it activated.
var remoteFlakeRevPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// remoteFlakeExample is the shape a deploy needs, quoted in every refusal so an
// operator reading a failed job knows what to write in the catalog.
const remoteFlakeExample = "git+https://github.com/owner/repo?rev=<40-character commit id>"

// ValidateRemoteFlakeRef enforces the shape of a flake reference that can be
// deployed to a host that is not this machine.
//
// A host created by the provisioner has no checkout, so a relative reference
// resolves against a directory that does not exist there. Rather than fail on
// the host with a confusing Nix error, a deploy over the control plane refuses a
// relative reference here and names the fix.
//
// Three rules make the reference deployable and reproducible, and each refusal
// names what is wrong:
//
//   - a fully qualified scheme, so the host can fetch the flake with no checkout;
//   - no fragment: the reference names a flake, never an output. Activation is
//     always scripts/bootstrap.sh with the `fleet` profile, which appends its own
//     `#home-manager` and `#fleet`, and `nix flake metadata` refuses a fragment
//     outright, so a catalog fragment could only claim an output that is never
//     activated or break the revision resolution;
//   - an exact 40-character commit id, as a `?rev=` query parameter of a URL or as
//     the final path segment of a forge shorthand. A floating branch resolves to
//     whatever moved since the review, so it is refused rather than pinned late.
func ValidateRemoteFlakeRef(ref string) error {
	if err := validateFlakeRef(ref); err != nil {
		return Invalid("flake_ref", err.Error())
	}
	if !remoteFlakeSchemePattern.MatchString(ref) {
		return Invalid("flake_ref", fmt.Sprintf(
			"%q is a local reference; a host has no checkout to resolve it against, so the deploy needs a fully qualified one such as %s",
			ref, remoteFlakeExample))
	}
	if strings.Contains(ref, "#") {
		return Invalid("flake_ref", fmt.Sprintf(
			"%q carries a fragment; the deploy always activates the fleet profile through scripts/bootstrap.sh, so the reference names the flake alone, as in %s",
			ref, remoteFlakeExample))
	}
	rev, hasRev := remoteFlakeRev(ref)
	if !hasRev {
		return Invalid("flake_ref", fmt.Sprintf(
			"%q is not revision-pinned; a branch or tag can move between the review and the deploy, so the deploy needs the exact commit it activates, as in %s",
			ref, remoteFlakeExample))
	}
	if !remoteFlakeRevPattern.MatchString(rev) {
		return Invalid("flake_ref", fmt.Sprintf(
			"%q pins revision %q, which is not a 40-character lowercase-hex commit id; the deploy records the revision it activated, so the pin must be the exact commit, as in %s",
			ref, rev, remoteFlakeExample))
	}
	return nil
}

// PinnedFlakeRevision returns the commit a remote reference pins: the `rev=`
// query parameter of a URL, or the final path segment of a forge shorthand. It
// reads the part before any fragment and reports false when nothing is pinned.
// A reference ValidateRemoteFlakeRef accepted always has one.
func PinnedFlakeRevision(ref string) (string, bool) {
	target, _, _ := strings.Cut(ref, "#")
	return remoteFlakeRev(target)
}

// remoteFlakeRev extracts the revision a fully qualified reference pins: the
// `rev=` query parameter, or the final path segment of a forge shorthand. It
// reports false when the location names no revision at all.
func remoteFlakeRev(target string) (string, bool) {
	if match := remoteFlakeRevQueryPattern.FindStringSubmatch(target); match != nil {
		return match[1], true
	}
	if remoteFlakeForgePattern.MatchString(target) {
		if slash := strings.LastIndex(target, "/"); slash >= 0 {
			return target[slash+1:], true
		}
	}
	return "", false
}

// Catalog is the immutable set of approved profiles.
type Catalog struct {
	profiles map[string]Profile
}

// NewCatalog validates and indexes approved profiles.
func NewCatalog(profiles []Profile) (Catalog, error) {
	if len(profiles) == 0 {
		return Catalog{}, fmt.Errorf("no approved host profiles configured")
	}
	byName := make(map[string]Profile, len(profiles))
	for _, p := range profiles {
		p = normalizeProfile(p)
		if err := ValidateProfile(p); err != nil {
			return Catalog{}, err
		}
		if _, dup := byName[p.Name]; dup {
			return Catalog{}, fmt.Errorf("duplicate host profile %q", p.Name)
		}
		byName[p.Name] = p
	}
	return Catalog{profiles: byName}, nil
}

// Profile returns the approved profile with this name. The provider adapters
// use it to resolve a size key server-side, so a request cannot name a shape
// the catalog does not approve.
func (c Catalog) Profile(name string) (Profile, bool) {
	profile, ok := c.profiles[name]
	return profile, ok
}

// Profiles returns the approved profiles sorted by name.
func (c Catalog) Profiles() []Profile {
	out := make([]Profile, 0, len(c.profiles))
	for _, p := range c.profiles {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ResolvedHostSpec is the fully server-side-resolved request. It is the only
// thing the application layer hands to Temporal, and it contains no secrets.
type ResolvedHostSpec struct {
	Name         string
	Provider     Provider
	Profile      string
	Region       string
	Size         string
	InstanceType string
	DiskGB       int
	Tags         map[string]string
	// SecretBundles maps approved bundle names to per-host path templates. Call
	// Bundles with the generated host identity to render the concrete references.
	SecretBundles SecretBundles
	FlakeRef      string
}

// Bundles renders the profile's approved bundle templates for one host. The
// host identity is server-generated, so the caller cannot choose which KV paths
// the host is granted; the result is what travels in host, workflow, and job
// records (references only).
func (s ResolvedHostSpec) Bundles(hostID string) ([]string, error) {
	bundles, err := s.SecretBundles.Render(hostID)
	if err != nil {
		return nil, err
	}
	host, err := NewHostIdentity(hostID, s.Name)
	if err != nil {
		return nil, err
	}
	for _, ref := range bundles {
		if err := host.ValidateHostBundle(ref); err != nil {
			return nil, err
		}
	}
	return bundles, nil
}

// Resolve validates a client request against the approved catalog and applies
// the profile's size, tag, and secret mappings. Everything a provider needs is
// derived here; the client only chose name, profile, region, and size.
func (c Catalog) Resolve(req CreateHostRequest) (ResolvedHostSpec, error) {
	if err := ValidateHostName(req.Name); err != nil {
		return ResolvedHostSpec{}, err
	}
	provider, err := ValidateProvider(req.Provider)
	if err != nil {
		return ResolvedHostSpec{}, err
	}
	if req.Profile == "" {
		return ResolvedHostSpec{}, Invalid("profile", "is required")
	}
	profile, ok := c.profiles[req.Profile]
	if !ok {
		return ResolvedHostSpec{}, Invalid("profile", fmt.Sprintf("%q is not an approved profile", req.Profile))
	}
	if profile.Provider != provider {
		return ResolvedHostSpec{}, Invalid("provider", fmt.Sprintf("profile %q is not available on provider %q", profile.Name, provider))
	}
	if req.Region == "" {
		return ResolvedHostSpec{}, Invalid("region", "is required")
	}
	if !containsString(profile.Regions, req.Region) {
		return ResolvedHostSpec{}, Invalid("region", fmt.Sprintf("%q is not an approved region for profile %q", req.Region, profile.Name))
	}
	sizeName := req.Size
	if sizeName == "" {
		return ResolvedHostSpec{}, Invalid("size", "is required")
	}
	size, ok := profile.Sizes[sizeName]
	if !ok {
		return ResolvedHostSpec{}, Invalid("size", fmt.Sprintf("%q is not an approved size for profile %q", sizeName, profile.Name))
	}
	tags := cloneStringMap(profile.Tags)
	tags["Name"] = req.Name
	tags["fleet-managed"] = "true"
	tags["fleet-profile"] = profile.Name
	return ResolvedHostSpec{
		Name:          req.Name,
		Provider:      provider,
		Profile:       profile.Name,
		Region:        req.Region,
		Size:          sizeName,
		InstanceType:  size.InstanceType,
		DiskGB:        size.DiskGB,
		Tags:          tags,
		SecretBundles: profile.SecretBundles.clone(),
		FlakeRef:      profile.FlakeRef,
	}, nil
}

func normalizeProfile(p Profile) Profile {
	if p.Tags == nil {
		p.Tags = map[string]string{}
	}
	if p.SecretBundles == nil {
		p.SecretBundles = SecretBundles{}
	}
	sizes := make(map[string]SizeSpec, len(p.Sizes))
	for name, size := range p.Sizes {
		if size.Name == "" {
			size.Name = name
		}
		sizes[name] = size
	}
	p.Sizes = sizes
	return p
}

func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
