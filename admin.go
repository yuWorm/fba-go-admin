package admin

import (
	"context"
	"io"

	fba "github.com/yuWorm/fba-go"
	adminruntime "github.com/yuWorm/fba-go-admin/internal/runtime"
	"github.com/yuWorm/fba-go/core/di"
	"github.com/yuWorm/fba-go/core/plugin"
)

// Options defines the project-owned extension points used before the official
// modules are registered and the admin command is executed.
type Options struct {
	Configure func(*di.Container) error
	Register  func(*plugin.Registry) error
	Out       io.Writer
	Err       io.Writer
}

// Run loads application configuration, composes official and project modules,
// and executes the admin command. Project providers are configured before any
// plugin registration so official modules can resolve overrides from DI.
func Run(ctx context.Context, args []string, opts Options) error {
	cfg, err := fba.LoadOptionsFromEnv()
	if err != nil {
		return err
	}
	runtime, err := adminruntime.NewWithOptions(adminruntime.Options{
		Config:    cfg,
		Configure: opts.Configure,
		Register:  opts.Register,
		Out:       opts.Out,
		Err:       opts.Err,
	})
	if err != nil {
		return err
	}
	return runtime.Execute(ctx, args)
}
