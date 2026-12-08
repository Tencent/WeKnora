package types

import "errors"

var ErrClientTurnExists = errors.New("client turn already exists")
var ErrClientTurnLeaseLost = errors.New("client turn execution lease was lost")
