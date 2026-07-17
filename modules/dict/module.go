package dict

import (
	internaldict "github.com/yuWorm/fba-go-admin/internal/app/dict"
	"github.com/yuWorm/fba-go/core/plugin"
)

// FBAPlugin exposes the official dictionary module without exposing its internal implementation packages.
func FBAPlugin() plugin.Module {
	return internaldict.FBAPlugin()
}
