package notice

import (
	internalnotice "github.com/yuWorm/fba-go-admin/internal/app/notice"
	"github.com/yuWorm/fba-go/core/plugin"
)

// FBAPlugin exposes the official notice module without exposing its internal implementation packages.
func FBAPlugin() plugin.Module {
	return internalnotice.FBAPlugin()
}
