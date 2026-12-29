package validator

import (
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

const (
	MaxURLLength   = 2048
	MaxTitleLength = 200
)

var (
	slugRegex = regexp.MustCompile(`^[A-Za-z0-9_-]{3,32}$`)

	// Default reserved prefixes/slugs so custom back-halves cannot shadow API or system routes.
	defaultReservedSlugs = map[string]struct{}{
		"api": {}, "health": {}, "metrics": {}, "admin": {},
		"login": {}, "register": {}, "logout": {}, "dashboard": {},
		"a": {}, "data": {}, "sso": {}, "static": {}, "assets": {},
		"docs": {}, "favicon.ico": {}, "robots.txt": {}, "sitemap.xml": {},
	}

	cgnatPrefix     = netip.MustParsePrefix("100.64.0.0/10")
	thisNet         = netip.MustParsePrefix("0.0.0.0/8")
	ietfProtoPrefix = netip.MustParsePrefix("192.0.0.0/24")
	benchPrefix     = netip.MustParsePrefix("198.18.0.0/15")
	reservedV4      = netip.MustParsePrefix("240.0.0.0/4")
)

// Validator checks external URLs, custom back-halves, expiry values, and UTM tags.
type Validator struct {
	shortDomains  map[string]struct{}
	abuseHosts    map[string]struct{}
	reservedSlugs map[string]struct{}
}

// New creates a Validator configured from environment lists.
func New(shortDomains, abuseBlockedHosts []string) *Validator {
	sd := make(map[string]struct{}, len(shortDomains))
	for _, d := range shortDomains {
		clean := normalizeHost(d)
		if clean != "" {
			sd[clean] = struct{}{}
		}
	}
	ab := make(map[string]struct{}, len(abuseBlockedHosts))
	for _, h := range abuseBlockedHosts {
		clean := normalizeHost(h)
		if clean != "" {
			ab[clean] = struct{}{}
		}
	}
	return &Validator{
		shortDomains:  sd,
		abuseHosts:    ab,
		reservedSlugs: defaultReservedSlugs,
	}
}

// ValidateDestinationURL validates syntax, scheme, length, loop protection, SSRF rules, and abuse blocklist.
// If utm contains parameters, they are merged into the returned normalized URL string.
func (v *Validator) ValidateDestinationURL(raw string, utm domain.UTMParams) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", apperror.BadRequest(apperror.CodeInvalidLongURL, "Destination URL is required.", "destination_url")
	}
	if len(trimmed) > MaxURLLength {
		return "", apperror.BadRequest(apperror.CodeInvalidLongURL, "Destination URL must not exceed 2048 characters.", "destination_url")
	}
	if containsControlChar(trimmed) {
		return "", apperror.BadRequest(apperror.CodeInvalidLongURL, "Destination URL must not contain control characters.", "destination_url")
	}

	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", apperror.BadRequest(apperror.CodeInvalidLongURL, "Must be a valid absolute URL including scheme (https:// or http://).", "destination_url")
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", apperror.BadRequest(apperror.CodeInvalidScheme, "Only http:// and https:// destination URLs are permitted.", "destination_url")
	}

	if parsed.User != nil {
		return "", apperror.BadRequest(apperror.CodeInvalidLongURL, "Embedded userinfo credentials are not permitted in destination URLs.", "destination_url")
	}

	host := normalizeHost(parsed.Hostname())
	if host == "" {
		return "", apperror.BadRequest(apperror.CodeInvalidLongURL, "Destination URL must include a valid hostname.", "destination_url")
	}

	// Recursive short-domain loop guard (e.g. preventing ltl.sh -> ltl.sh chains).
	if v.isShortDomain(host) {
		return "", apperror.BadRequest(apperror.CodeAlreadyShortLink, "Recursive shortening of our own short domain is blocked to prevent redirect loops.", "destination_url")
	}

	// SSRF / internal network guard.
	if isBlockedSSRFHost(host) {
		return "", apperror.BadRequest(apperror.CodeSSRFBlockedHost, "Loopback, private, link-local, and internal hosts are not permitted.", "destination_url")
	}

	// Synchronous creation-time abuse/AUP blocklist.
	if v.isAbuseHost(host) {
		return "", apperror.BadRequest(apperror.CodeFailedAbuseCheck, "Destination host is blocked under the Acceptable Use Policy.", "destination_url")
	}

	if utm.HasAny() {
		q := parsed.Query()
		setIfNonEmpty(q, "utm_source", utm.UTMSource)
		setIfNonEmpty(q, "utm_medium", utm.UTMMedium)
		setIfNonEmpty(q, "utm_campaign", utm.UTMCampaign)
		setIfNonEmpty(q, "utm_term", utm.UTMTerm)
		parsed.RawQuery = q.Encode()
	}

	finalURL := parsed.String()
	if len(finalURL) > MaxURLLength {
		return "", apperror.BadRequest(apperror.CodeInvalidLongURL, "Final URL with UTM parameters exceeds 2048 characters.", "destination_url")
	}
	return finalURL, nil
}

// ValidateCustomSlug validates optional custom back-halves and rejects reserved system names.
func (v *Validator) ValidateCustomSlug(raw string) (string, error) {
	slug := strings.TrimSpace(raw)
	if slug == "" {
		return "", nil
	}
	if !slugRegex.MatchString(slug) {
		return "", apperror.BadRequest(
			apperror.CodeInvalidKeyword,
			"Custom back-half must be 3-32 characters using only letters, numbers, hyphens (-), and underscores (_).",
			"custom_slug",
		)
	}
	if _, reserved := v.reservedSlugs[strings.ToLower(slug)]; reserved {
		return "", apperror.BadRequest(
			apperror.CodeReservedSlug,
			"That back-half is reserved for system routes.",
			"custom_slug",
		)
	}
	return slug, nil
}

// ValidateTitle sanitizes and bounds optional link titles.
func ValidateTitle(raw string) (string, error) {
	title := strings.TrimSpace(raw)
	if len(title) > MaxTitleLength {
		return "", apperror.BadRequest(apperror.CodeInvalidJSON, "Title must not exceed 200 characters.", "title")
	}
	return title, nil
}

// ResolveExpiry computes an optional UTC expiration timestamp from expires_in or explicit expires_at.
func ResolveExpiry(expiresIn string, expiresAt *time.Time, now time.Time) (*time.Time, error) {
	if expiresAt != nil {
		utc := expiresAt.UTC()
		if !utc.After(now) {
			return nil, apperror.BadRequest(apperror.CodeInvalidExpiry, "expires_at must be in the future.", "expires_at")
		}
		return &utc, nil
	}

	switch strings.ToLower(strings.TrimSpace(expiresIn)) {
	case "", "never":
		return nil, nil
	case "24h":
		t := now.Add(24 * time.Hour).UTC()
		return &t, nil
	case "7d":
		t := now.Add(7 * 24 * time.Hour).UTC()
		return &t, nil
	case "30d":
		t := now.Add(30 * 24 * time.Hour).UTC()
		return &t, nil
	case "90d":
		t := now.Add(90 * 24 * time.Hour).UTC()
		return &t, nil
	default:
		return nil, apperror.BadRequest(apperror.CodeInvalidExpiry, "expires_in must be one of: never, 24h, 7d, 30d, 90d.", "expires_in")
	}
}

// ShortDomains returns the normalized list of configured short domains.
func (v *Validator) ShortDomains() []string {
	if v == nil || len(v.shortDomains) == 0 {
		return nil
	}
	out := make([]string, 0, len(v.shortDomains))
	for d := range v.shortDomains {
		out = append(out, d)
	}
	return out
}

// IsShortDomain reports whether host matches or is a subdomain of a configured short domain.
func (v *Validator) IsShortDomain(host string) bool {
	if v == nil {
		return false
	}
	return v.isShortDomain(normalizeHost(host))
}

// IsBlockedHost reports whether host is blocked by SSRF or abuse rules.
func (v *Validator) IsBlockedHost(host string) bool {
	norm := normalizeHost(host)
	if norm == "" || isBlockedSSRFHost(norm) {
		return true
	}
	if v != nil && v.isAbuseHost(norm) {
		return true
	}
	return false
}

func (v *Validator) isShortDomain(host string) bool {
	if _, ok := v.shortDomains[host]; ok {
		return true
	}
	for domain := range v.shortDomains {
		if strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func (v *Validator) isAbuseHost(host string) bool {
	if _, ok := v.abuseHosts[host]; ok {
		return true
	}
	for blocked := range v.abuseHosts {
		if strings.HasSuffix(host, "."+blocked) {
			return true
		}
	}
	return false
}

func isBlockedSSRFHost(host string) bool {
	if host == "localhost" || host == "metadata" || host == "metadata.goog" || host == "instance-data" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") {
		return true
	}
	// Strip IPv6 zone index if present (e.g. fe80::1%eth0).
	ipCandidate := host
	if idx := strings.IndexByte(ipCandidate, '%'); idx >= 0 {
		ipCandidate = ipCandidate[:idx]
	}
	if addr, err := netip.ParseAddr(ipCandidate); err == nil {
		return isBlockedIP(addr)
	}
	if addr, ok := parseLegacyIPv4(ipCandidate); ok {
		return isBlockedIP(addr)
	}
	return false
}

func isBlockedIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() ||
		cgnatPrefix.Contains(addr) || thisNet.Contains(addr) ||
		ietfProtoPrefix.Contains(addr) || benchPrefix.Contains(addr) ||
		reservedV4.Contains(addr) {
		return true
	}
	return false
}

// parseLegacyIPv4 parses non-canonical IPv4 host notations accepted by browsers and OS resolvers
// (decimal integer, hex 0x..., leading-zero octal, and 1-3 part shorthand forms like 127.1).
func parseLegacyIPv4(host string) (netip.Addr, bool) {
	if host == "" {
		return netip.Addr{}, false
	}
	parts := strings.Split(host, ".")
	if len(parts) < 1 || len(parts) > 4 {
		return netip.Addr{}, false
	}
	nums := make([]uint64, len(parts))
	for i, part := range parts {
		if part == "" {
			return netip.Addr{}, false
		}
		var (
			val uint64
			err error
		)
		switch {
		case strings.HasPrefix(part, "0x") || strings.HasPrefix(part, "0X"):
			if len(part) == 2 {
				return netip.Addr{}, false
			}
			val, err = strconv.ParseUint(part[2:], 16, 64)
		case len(part) > 1 && part[0] == '0':
			val, err = strconv.ParseUint(part[1:], 8, 64)
		default:
			val, err = strconv.ParseUint(part, 10, 64)
		}
		if err != nil {
			return netip.Addr{}, false
		}
		nums[i] = val
	}

	var ip uint32
	switch len(nums) {
	case 1:
		if nums[0] > 0xFFFFFFFF {
			return netip.Addr{}, false
		}
		ip = uint32(nums[0])
	case 2:
		if nums[0] > 0xFF || nums[1] > 0xFFFFFF {
			return netip.Addr{}, false
		}
		ip = uint32(nums[0]<<24 | nums[1])
	case 3:
		if nums[0] > 0xFF || nums[1] > 0xFF || nums[2] > 0xFFFF {
			return netip.Addr{}, false
		}
		ip = uint32(nums[0]<<24 | nums[1]<<16 | nums[2])
	case 4:
		if nums[0] > 0xFF || nums[1] > 0xFF || nums[2] > 0xFF || nums[3] > 0xFF {
			return netip.Addr{}, false
		}
		ip = uint32(nums[0]<<24 | nums[1]<<16 | nums[2]<<8 | nums[3])
	}
	return netip.AddrFrom4([4]byte{
		byte(ip >> 24),
		byte(ip >> 16),
		byte(ip >> 8),
		byte(ip),
	}), true
}

func containsControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func normalizeHost(raw string) string {
	h := strings.ToLower(strings.TrimSpace(raw))
	h = strings.TrimSuffix(h, ".")
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	return h
}

func setIfNonEmpty(q url.Values, key, val string) {
	v := strings.TrimSpace(val)
	if v != "" {
		q.Set(key, v)
	}
}
