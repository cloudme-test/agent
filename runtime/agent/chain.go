package agent

import (
	"context"
	"time"
)

// chainLoop fetches the release key chain about once a day until ctx ends
// (upgrade.Upgrader.RefreshChainPeriodic): the first time after a random part
// of ChainRefreshEvery, then every [0.9, 1.1] × ChainRefreshEvery, so that
// nodes started together (after an upgrade wave) do not ask the center
// together. A node thus learns a key transition or a revocation within about a
// day, upgrade or not. The fetch never waits for one in flight, and a failure
// is only counted and logged by the upgrader.
func (a *agent) chainLoop(ctx context.Context) {
	wait := a.randUpTo(a.c.ChainRefreshEvery)
	for sleepOn(ctx, wait) {
		a.upg.RefreshChainPeriodic(ctx)
		wait = time.Duration((0.9 + 0.2*a.rand()) * float64(a.c.ChainRefreshEvery))
	}
}
