package core

import (
    "database/sql"
    "errors"
    "github.com/ncruces/go-sqlite3"
    "net/url"
    "path/filepath"
    "strings"
    "testing"
)

// Limit only this temporary SQLite database. Never exhaust the host filesystem.
func TestWALAdmissionFaults(t *testing.T){
    for _,fault:=range []string{"full","locked"}{
        t.Run(fault,func(t *testing.T){
            root:=t.TempDir()
            g:=muxOpen(t,root,&multiplexBroker{})
            owner:=muxSubject("fault")
            id,err:=g.Create(owner);if err!=nil{t.Fatal(err)}
            submit:=func()error{
                _,err:=g.Submit(owner,id,"key",strings.Repeat("x",32768),muxCurrent)
                return err
            }
            switch fault{
            case "full":
                var pages,cap int
                if err=g.db.QueryRow("PRAGMA page_count").Scan(&pages);err!=nil{t.Fatal(err)}
                if err=g.db.QueryRow("PRAGMA max_page_count=1").Scan(&cap);err!=nil||cap!=pages{t.Fatal(err,cap,pages)}
                if err=submit();!errors.Is(err,sqlite3.FULL){t.Fatal("expected SQLITE_FULL",err)}
                if _,err=g.db.Exec("PRAGMA max_page_count=65536");err!=nil{t.Fatal(err)}
            case "locked":
                // Simulate an external SQLite writer, not a second service.
                uri:=url.URL{Scheme:"file",Path:filepath.Join(root,"consumer.sqlite")}
                other,err:=sql.Open("sqlite3",uri.String()+"?mode=rw&_txlock=immediate");if err!=nil{t.Fatal(err)}
                defer other.Close()
                tx,err:=other.Begin();if err!=nil{t.Fatal(err)}
                defer tx.Rollback()
                if _,err=g.db.Exec("PRAGMA busy_timeout=20");err!=nil{t.Fatal(err)}
                if err=submit();!errors.Is(err,sqlite3.BUSY){t.Fatal("expected SQLITE_BUSY",err)}
                if err=tx.Rollback();err!=nil{t.Fatal(err)}
            }
            var n int
            if err=g.db.QueryRow("SELECT (SELECT count(*) FROM messages)+(SELECT count(*) FROM tasks)+(SELECT count(*) FROM usage)").Scan(&n);err!=nil||n!=0{t.Fatal("partial admission",n,err)}
            if err=submit();err!=nil{t.Fatal(err)}
            ev:=muxEvents(t,g,owner,id)
            if len(ev)==0||ev[len(ev)-1].Kind!="done"{t.Fatal("retry failed")}
            if err=g.db.QueryRow("SELECT count(*) FROM messages").Scan(&n);err!=nil||n!=1{t.Fatal("bad retry count",n,err)}
        })
    }
}
