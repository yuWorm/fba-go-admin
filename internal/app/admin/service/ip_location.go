package service

import (
	"context"
	"fmt"
	"strings"

	ip2region "github.com/lionsoul2014/ip2region/binding/golang/service"
	"github.com/yuWorm/fba-go/core/config"
)

type IPLocation struct {
	Country *string
	Region  *string
	City    *string
}

type IPLocationResolver interface {
	ResolveIPLocation(ctx context.Context, ip string) (IPLocation, error)
}

type IPLocationResolverCloser interface {
	IPLocationResolver
	Close()
}

// NewIPLocationResolver keeps IP parsing opt-in because generated projects do
// not ship xdb data files. Enabling ip2region without a configured database is
// treated as a startup configuration error instead of silently recording empty
// locations.
func NewIPLocationResolver(opts config.IPLocationOptions) (IPLocationResolverCloser, error) {
	provider := strings.TrimSpace(strings.ToLower(opts.Provider))
	switch provider {
	case "", "none", "false", "disabled", "disable", "off":
		return nil, nil
	case "ip2region", "offline":
		return NewIP2RegionResolver(opts)
	default:
		return nil, fmt.Errorf("unsupported IP location provider %q", opts.Provider)
	}
}

type IP2RegionResolver struct {
	service *ip2region.Ip2Region
}

func NewIP2RegionResolver(opts config.IPLocationOptions) (*IP2RegionResolver, error) {
	cachePolicy, err := ip2region.CachePolicyFromName(opts.CachePolicy)
	if err != nil {
		return nil, err
	}
	searchers := opts.Searchers
	if searchers <= 0 {
		searchers = 20
	}
	var v4Config *ip2region.Config
	if strings.TrimSpace(opts.V4XDBPath) != "" {
		v4Config, err = ip2region.NewV4Config(cachePolicy, opts.V4XDBPath, searchers)
		if err != nil {
			return nil, fmt.Errorf("create ip2region v4 config: %w", err)
		}
	}
	var v6Config *ip2region.Config
	if strings.TrimSpace(opts.V6XDBPath) != "" {
		v6Config, err = ip2region.NewV6Config(cachePolicy, opts.V6XDBPath, searchers)
		if err != nil {
			return nil, fmt.Errorf("create ip2region v6 config: %w", err)
		}
	}
	if v4Config == nil && v6Config == nil {
		return nil, fmt.Errorf("ip2region requires IP_LOCATION_XDB_PATH or IP_LOCATION_V6_XDB_PATH")
	}
	svc, err := ip2region.NewIp2Region(v4Config, v6Config)
	if err != nil {
		return nil, err
	}
	return &IP2RegionResolver{service: svc}, nil
}

func (r *IP2RegionResolver) ResolveIPLocation(_ context.Context, ip string) (IPLocation, error) {
	region, err := r.service.Search(strings.TrimSpace(ip))
	if err != nil {
		return IPLocation{}, err
	}
	return ip2RegionLocation(region), nil
}

func (r *IP2RegionResolver) Close() {
	if r != nil && r.service != nil {
		r.service.Close()
	}
}

func ip2RegionLocation(region string) IPLocation {
	parts := strings.Split(region, "|")
	if len(parts) < 3 {
		return IPLocation{}
	}
	// ip2region returns country|region|city|isp|code; admin logs only model the
	// first three fields to stay aligned with the Python implementation.
	return IPLocation{
		Country: normalizedLocationPart(parts[0]),
		Region:  normalizedLocationPart(parts[1]),
		City:    normalizedLocationPart(parts[2]),
	}
}

func normalizedLocationPart(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" || value == "0" {
		return nil
	}
	return &value
}
