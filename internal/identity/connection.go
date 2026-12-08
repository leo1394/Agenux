package identity

import (
    "context"
    "errors"
    "net"
    "sync"
    "time"
)

var ErrAuthentication = errors.New("MFA verification required")
var ErrRevoked = errors.New("connection authorization revoked")
var ErrInitialize = errors.New("Initialize first")
var ErrInitialized = errors.New("Invalid initialization")

// Connection binds authentication to the kernel peer and original mapping.
// The transport owner calls Close on EOF, timeout or shutdown. No public API
// accepts a caller-supplied principal or grants a pre-authenticated connection.
// A dispatcher must call Authorize for each operation, then apply resource-level
// checks; this object alone does not authorize any session or task ID.
type Connection struct {
    mu sync.Mutex
    principal Principal
    resolve func()(Principal,error)
    mfa *MFA
    initialized bool
    authenticated bool
    closed bool
    ctx context.Context
    cancel context.CancelFunc
}

func NewConnection(peer *net.UnixConn,mapping string,mfa *MFA)(*Connection,error){
    if peer==nil||mfa==nil{return nil,ErrAuthentication}
    raw,err:=peer.SyscallConn();if err!=nil{return nil,ErrRevoked}
    var uid uint32;var credentialError error
    if err=raw.Control(func(fd uintptr){uid,credentialError=PeerUID(int(fd))});err!=nil||credentialError!=nil{return nil,ErrRevoked}
    resolve:=func()(Principal,error){
        rows,err:=ReadPrincipals(mapping);if err!=nil{return Principal{},ErrRevoked}
        p,ok:=rows[uid];if !ok||!SystemAccess(p){return Principal{},ErrRevoked}
        return p,nil
    }
    p,err:=resolve();if err!=nil{return nil,err}
    return newBoundConnection(p,resolve,mfa),nil
}
func newBoundConnection(p Principal,resolve func()(Principal,error),mfa *MFA)*Connection{
    ctx,cancel:=context.WithCancel(context.Background())
    return &Connection{principal:p,resolve:resolve,mfa:mfa,ctx:ctx,cancel:cancel}
}
func (c *Connection) Context()context.Context{return c.ctx}
func (c *Connection) closeLocked(){c.closed=true;c.authenticated=false;c.cancel()}
func (c *Connection) Close(){c.mu.Lock();defer c.mu.Unlock();c.closeLocked()}
func (c *Connection) checkLocked()error{
    if c.closed{return ErrRevoked}
    p,err:=c.resolve()
    if err!=nil||p!=c.principal{c.closeLocked();return ErrRevoked}
    return nil
}
func (c *Connection) Initialize()error{
    c.mu.Lock();defer c.mu.Unlock()
    if err:=c.checkLocked();err!=nil{return err}
    if c.initialized{return ErrInitialized}
    c.initialized=true;return nil
}
func (c *Connection) Authenticate(code string)error{
    c.mu.Lock();defer c.mu.Unlock()
    if err:=c.checkLocked();err!=nil{return err}
    if !c.initialized{return ErrInitialize}
    if c.authenticated{return ErrInitialized}
    ok,err:=c.mfa.Verify(code,time.Now())
    if err!=nil{c.closeLocked();return ErrAuthentication}
    if !ok{return ErrAuthentication}
    // Recheck after persistence; access may have been revoked while verifying.
    if err:=c.checkLocked();err!=nil{return err}
    c.authenticated=true;return nil
}
func (c *Connection) Authorize()(Principal,error){
    c.mu.Lock();defer c.mu.Unlock()
    if err:=c.checkLocked();err!=nil{return Principal{},err}
    if !c.initialized{return Principal{},ErrInitialize}
    if !c.authenticated{return Principal{},ErrAuthentication}
    return c.principal,nil
}

// CheckAccess permits the transport watcher to revoke an idle connection without
// requiring initialization or MFA to have finished. It never grants access.
func (c *Connection) CheckAccess()error{
    c.mu.Lock();defer c.mu.Unlock();return c.checkLocked()
}
