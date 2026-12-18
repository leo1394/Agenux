//go:build !linux

package execution

import (
    "agenux-cli/internal/adapter"
    "context"
    "errors"
)

func(rt TextRuntime)checkHeadless()error{return checkSandbox()}
type workerPool struct{}
func newWorkerPool(TextRuntime)*workerPool{return nil}
func(*workerPool)close(){}
func(rt TextRuntime)validateCodex()error{return checkSandbox()}
func CodexWorker(model string)error{return checkSandbox()}
func checkSandbox()error{return errors.New("consumer CLI sandbox requires Linux bubblewrap")}
func(rt TextRuntime)sandbox(context.Context,adapter.ModelInput,func(string)error)error{return checkSandbox()}

func(rt TextRuntime)catalogue(ctx context.Context,current string)(string,error){return "",checkSandbox()}
