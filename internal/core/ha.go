package core

import "context"

type haState struct {
	Mode string // active | standby
}

func (a *App) initHA() {
	a.ha.Mode = "active"
	if a.Cfg.Role == "standby" {
		a.ha.Mode = "standby"
	}
}

func (a *App) haLoop(ctx context.Context) { <-ctx.Done() }
