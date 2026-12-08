package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/execution"
    "errors"
    "fmt"
    "testing"
)

func TestNativeErrorsRemainClassifiedWithoutDetail(t *testing.T){
    for _,known:=range []error{execution.ErrPiTurnTransport,execution.ErrPiTurnProtocol,execution.ErrPiTurnProvider,execution.ErrPiTurnIncomplete,execution.ErrPiTurn,execution.ErrIsolation,adapter.ErrProfile,adapter.ErrBinding,adapter.ErrUncertain,adapter.ErrNative}{
        if got:=safeError(fmt.Errorf("private diagnostic: %w",known));got!=known.Error(){t.Fatalf("classification: %q",got)}
    }
    if got:=safeError(errors.New("private credential or provider response"));got!="OPERATION_FAILED"{t.Fatal("unclassified detail exposed")}
}
