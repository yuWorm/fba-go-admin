package config

import (
	internalconfig "github.com/yuWorm/fba-go-admin/internal/app/config"
	"github.com/yuWorm/fba-go/core/plugin"
)

// FBAPlugin exposes the official config module without exposing its internal implementation packages.
func FBAPlugin() plugin.Module {
	return internalconfig.FBAPlugin()
}
