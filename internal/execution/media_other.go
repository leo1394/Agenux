//go:build !linux

package execution

import (
    "context"
    "errors"
)

func(rt TextRuntime)checkMedia()error{
    if len(rt.InputModes.Programs())!=0{return errors.New("local media conversion requires Linux bubblewrap")}
    return nil
}
func(rt TextRuntime)convertMedia(context.Context,string,[]string,[]byte,int)([]byte,error){return nil,ErrIsolation}
