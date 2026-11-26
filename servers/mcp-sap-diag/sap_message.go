package main

import "context"

// present preserves the public action path while projecting the observed
// screen. Message text is resolved from the same DIAG response in u.view.
func (u *sapUI) present(_ context.Context, snapshot uiSnapshot) sapView {
	return u.view(snapshot)
}
