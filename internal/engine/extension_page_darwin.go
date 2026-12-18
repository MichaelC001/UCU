package engine

import (
	"context"

	"ucu/internal/platform"
)

// OpenExtensionPage handles the user's click on Open Extensions.
func (e *Engine) OpenExtensionPage(ctx context.Context, app platform.AppInfo, page string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := platform.OpenURL(page, app.Path)
	return err
}
