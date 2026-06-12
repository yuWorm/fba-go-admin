package service

import (
	"context"
	"strings"
)

const unknownClientValue = "未知"

func NewRequestMetadata(ip string, userAgent string) RequestMetadata {
	return NewRequestMetadataWithResolver(context.Background(), ip, userAgent, nil)
}

func NewRequestMetadataWithResolver(ctx context.Context, ip string, userAgent string, resolver IPLocationResolver) RequestMetadata {
	userAgent = strings.TrimSpace(userAgent)
	meta := RequestMetadata{
		IP:        defaultClientIP(ip),
		UserAgent: optionalMetadataString(userAgent),
	}
	meta.OS, meta.Browser, meta.Device = parseUserAgent(userAgent)
	if resolver != nil {
		// Location enrichment is diagnostic metadata. A bad private IP, missing
		// record, or temporary resolver failure must not fail login or logging.
		if location, err := resolver.ResolveIPLocation(ctx, meta.IP); err == nil {
			meta.Country = location.Country
			meta.Region = location.Region
			meta.City = location.City
		}
	}
	return meta
}

func defaultClientIP(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" || ip == "0.0.0.0" || ip == "::" {
		return "127.0.0.1"
	}
	return ip
}

// The template keeps UA parsing dependency-free so generated projects do not
// pull a device database by default. It covers common admin browser clients and
// leaves exact device recognition to project-specific replacement if needed.
func parseUserAgent(userAgent string) (*string, *string, *string) {
	if strings.TrimSpace(userAgent) == "" {
		return nil, nil, nil
	}
	return optionalMetadataString(parseOS(userAgent)),
		optionalMetadataString(parseBrowser(userAgent)),
		optionalMetadataString(parseDevice(userAgent))
}

func parseOS(userAgent string) string {
	lower := strings.ToLower(userAgent)
	switch {
	case strings.Contains(lower, "windows nt"):
		return "Windows"
	case strings.Contains(lower, "android"):
		return "Android"
	case strings.Contains(lower, "iphone"), strings.Contains(lower, "ipad"), strings.Contains(lower, "ipod"):
		return "iOS"
	case strings.Contains(lower, "mac os x"):
		return "macOS"
	case strings.Contains(lower, "cros"):
		return "Chrome OS"
	case strings.Contains(lower, "linux"):
		return "Linux"
	default:
		return ""
	}
}

func parseBrowser(userAgent string) string {
	lower := strings.ToLower(userAgent)
	switch {
	case strings.Contains(lower, "edg/"), strings.Contains(lower, "edgios/"), strings.Contains(lower, "edga/"):
		return "Edge"
	case strings.Contains(lower, "opr/"), strings.Contains(lower, "opera/"):
		return "Opera"
	case strings.Contains(lower, "crios/"), strings.Contains(lower, "chrome/"):
		return "Chrome"
	case strings.Contains(lower, "fxios/"), strings.Contains(lower, "firefox/"):
		return "Firefox"
	case strings.Contains(lower, "version/") && strings.Contains(lower, "safari/"):
		return "Safari"
	case strings.Contains(lower, "trident/"), strings.Contains(lower, "msie "):
		return "Internet Explorer"
	default:
		return ""
	}
}

func parseDevice(userAgent string) string {
	lower := strings.ToLower(userAgent)
	switch {
	case strings.Contains(lower, "ipad"):
		return "iPad"
	case strings.Contains(lower, "iphone"):
		return "iPhone"
	case strings.Contains(lower, "android") && strings.Contains(lower, "mobile"):
		return "Android Phone"
	case strings.Contains(lower, "android"):
		return "Android Tablet"
	case strings.Contains(lower, "mobile"):
		return "Mobile"
	case strings.Contains(lower, "tablet"):
		return "Tablet"
	default:
		return "Desktop"
	}
}

func metadataString(value *string, fallback string) string {
	if value == nil || strings.TrimSpace(*value) == "" {
		return fallback
	}
	return *value
}

func optionalMetadataString(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}
