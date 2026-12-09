package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

type SizeSpec struct {
	Name         string `json:"name"`
	InstanceType string `json:"instance_type"`
	DiskGB       int    `json:"disk_gb"`
}

type Profile struct {
	Name          string              `json:"name"`
	DisplayName   string              `json:"display_name"`
	Provider      Provider            `json:"provider"`
	Regions       []string            `json:"regions"`
	Sizes         map[string]SizeSpec `json:"sizes"`
	Tags          map[string]string   `json:"tags"`
	SecretBundles SecretBundles       `json:"secret_bundles"`
	FlakeRef      string              `json:"flake_ref"`
	TailnetTag    string              `json:"tailnet_tag"`
}

var (
	profileNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	regionPattern      = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]$`)
	flakeRefPattern    = regexp.MustCompile(`^[A-Za-z0-9.][A-Za-z0-9._~:/@?=+-]*(#[A-Za-z0-9._+-]+(\.[A-Za-z0-9._+-]+)*)?$`)
)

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
	if p.TailnetTag != "" {
		if err := ValidateTailnetTag(p.TailnetTag); err != nil {
			return fmt.Errorf("profile %q: %w", p.Name, err)
		}
	}
	return nil
}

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

var remoteFlakeSchemePattern = regexp.MustCompile(`^(github|gitlab|sourcehut|git\+https|git\+ssh|git\+file|tarball\+https|tarball\+file|path|flake):`)

var remoteFlakeRevQueryPattern = regexp.MustCompile(`[?&]rev=([^&#]*)`)

var remoteFlakeForgePattern = regexp.MustCompile(`^(github|gitlab|sourcehut):`)

var remoteFlakeRevPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

const remoteFlakeExample = "git+https://github.com/owner/repo?rev=<40-character commit id>"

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

func PinnedFlakeRevision(ref string) (string, bool) {
	target, _, _ := strings.Cut(ref, "#")
	return remoteFlakeRev(target)
}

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

type Catalog struct {
	profiles map[string]Profile
}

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

func (c Catalog) Profile(name string) (Profile, bool) {
	profile, ok := c.profiles[name]
	return profile, ok
}

func (c Catalog) Profiles() []Profile {
	out := make([]Profile, 0, len(c.profiles))
	for _, p := range c.profiles {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

type ResolvedHostSpec struct {
	Name          string
	Provider      Provider
	Profile       string
	Region        string
	Size          string
	InstanceType  string
	DiskGB        int
	Tags          map[string]string
	SecretBundles SecretBundles
	FlakeRef      string
}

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
