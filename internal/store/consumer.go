package store

import (
    "database/sql"
    "net/url"
    "os"
    "path/filepath"
    "syscall"

    _ "github.com/ncruces/go-sqlite3/driver"
    _ "github.com/ncruces/go-sqlite3/embed"
)

// The caller holds LockPrivateDir for the entire lifetime of this database.
func OpenConsumer(root string)(*sql.DB,error){
    path:=filepath.Join(root,"consumer.sqlite")
    for _,suffix:=range []string{"","-shm","-wal","-journal"}{
        flags:=os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK
        if suffix==""{flags|=os.O_CREATE}
        file,err:=os.OpenFile(path+suffix,flags,0600)
        if suffix!=""&&os.IsNotExist(err){continue}
        if err!=nil{return nil,err}
        err=privateFile(file,0600,1<<62)
        file.Close()
        if err!=nil{return nil,err}
    }
    uri:=url.URL{Scheme:"file",Path:path}
    db,err:=sql.Open("sqlite3",uri.String()+"?_pragma=foreign_keys(1)&_pragma=synchronous(FULL)&_pragma=busy_timeout(5000)&_txlock=immediate")
    if err!=nil{return nil,err}
    db.SetMaxOpenConns(1)
    var mode string
    if err=db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode);err!=nil||mode!="wal"{
        db.Close()
        if err!=nil{return nil,err}
        return nil,ErrUnsafe
    }
    return db,nil
}
