// SPDX-License-Identifier: GPL-2.0-only
package incremental

import "errors"

// Retention is opt-in. Keep*BaseEvery leaves checkpoint headroom for a new base
// and manual points; actual checkpoint inventory remains the admission limit.
type Retention struct {
	Keep      int `json:"keepChains"`
	BaseEvery int `json:"baseEvery"`
}

func (p Retention) Validate() error {
	if p.Keep < 1 || p.Keep > 16 || p.BaseEvery < 2 || p.BaseEvery > 32 || p.Keep*p.BaseEvery > 48 {
		return errors.New("Keep 1 to 16 chains, start a new base every 2 to 32 points, and keep the combined checkpoint budget at 48 or fewer.")
	}
	return nil
}
