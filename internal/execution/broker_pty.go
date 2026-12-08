//go:build darwin || linux

package execution

import (
    "os"
    "github.com/creack/pty"
)
func isolatedSize(file *os.File)(int,int,error){size,err:=pty.GetsizeFull(file);if err!=nil{return 0,0,err};return int(size.Cols),int(size.Rows),nil}
func isolatedResize(file *os.File,cols,rows int)error{if cols<1||cols>4096||rows<1||rows>4096{return ErrPlan};return pty.Setsize(file,&pty.Winsize{Cols:uint16(cols),Rows:uint16(rows)})}
