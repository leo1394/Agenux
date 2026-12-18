package adapter

import (
    "encoding/json"
    "errors"
)

var ErrSuspended=errors.New("execution step waiting for host")

// The restricted gateway owns this payload. No HTTP clients, reviewer
// closures, credentials or process state belong in a checkpoint.
type codexState struct{
    Model string
    Input []json.RawMessage
    Calls []functionCall
    Seen map[string]bool
    Round,Remaining,PayloadLimit int
}
