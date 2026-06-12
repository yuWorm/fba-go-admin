package service

import (
	"testing"

	"github.com/yuWorm/fba-go/core/config"
)

func TestNewIPLocationResolverDisabledByDefault(t *testing.T) {
	resolver, err := NewIPLocationResolver(config.IPLocationOptions{Provider: "none"})
	if err != nil {
		t.Fatalf("NewIPLocationResolver() error = %v", err)
	}
	if resolver != nil {
		t.Fatalf("NewIPLocationResolver() = %#v, want nil", resolver)
	}
}

func TestIP2RegionLocationMapsRegionParts(t *testing.T) {
	location := ip2RegionLocation("中国|广东省|深圳市|电信|CN")

	if metadataString(location.Country, "") != "中国" {
		t.Fatalf("Country = %q, want 中国", metadataString(location.Country, ""))
	}
	if metadataString(location.Region, "") != "广东省" {
		t.Fatalf("Region = %q, want 广东省", metadataString(location.Region, ""))
	}
	if metadataString(location.City, "") != "深圳市" {
		t.Fatalf("City = %q, want 深圳市", metadataString(location.City, ""))
	}
}

func TestIP2RegionLocationDropsEmptyOrZeroParts(t *testing.T) {
	location := ip2RegionLocation("0| |深圳市|电信|CN")

	if location.Country != nil {
		t.Fatalf("Country = %q, want nil", metadataString(location.Country, ""))
	}
	if location.Region != nil {
		t.Fatalf("Region = %q, want nil", metadataString(location.Region, ""))
	}
	if metadataString(location.City, "") != "深圳市" {
		t.Fatalf("City = %q, want 深圳市", metadataString(location.City, ""))
	}
}
