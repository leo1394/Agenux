import os,sys,socket,json,stat,select,termios,tty,fcntl,struct,signal,getpass,base64

class TerminalModes:
 # Baseline is deliberately unknown: do not let a remote PTY change host input
 # modes. Colors, cursor addressing and text still pass through. This sacrifices
 # optional mouse/focus/paste and enhanced keyboard protocols rather than
 # guessing the caller's original terminal settings on EOF.
 def __init__(self):self.buffer=b'';self.utf8=0
 def feed(self,data):
  self.buffer+=data;out=bytearray()
  while self.buffer:
   if self.buffer[0]!=27:
    byte=self.buffer[0]
    if not self.utf8 and byte==155:self.buffer=b'\x1b['+self.buffer[1:];continue
    if self.utf8 and 128<=byte<=191:self.utf8-=1
    else:self.utf8=1 if 194<=byte<=223 else 2 if 224<=byte<=239 else 3 if 240<=byte<=244 else 0
    out.append(byte);self.buffer=self.buffer[1:];continue
   if len(self.buffer)<2:break
   if self.buffer[1]==91:
    end=next((i for i in range(2,len(self.buffer)) if 64<=self.buffer[i]<=126),None)
    if end is None:
     if len(self.buffer)>4096:self.buffer=b''
     break
    seq=self.buffer[:end+1];self.buffer=self.buffer[end+1:]
    private=seq[2:3] in (b'?',b'>',b'<',b'=',b'!')
    # DEC changes/saves/restores, all kitty keyboard CSI-u modifiers and
    # modifyOtherKeys must never escape this unknown-baseline filter.
    if private and seq[-1:] in (b'h',b'l',b's',b'r',b'u',b'm',b'p'):continue
    out.extend(seq);continue
   if self.buffer[1] in (93,80,94,95):
    ends=[i+1 for i,b in enumerate(self.buffer[2:],2) if b==7]
    st=self.buffer.find(b'\x1b\\',2)
    if st>=0:ends.append(st+2)
    if not ends:
     if len(self.buffer)>1048576:self.buffer=b''
     break
    end=min(ends);out.extend(self.buffer[:end]);self.buffer=self.buffer[end:];continue
   if self.buffer[1] in (61,62,99):self.buffer=self.buffer[2:];continue
   out.extend(self.buffer[:2]);self.buffer=self.buffer[2:]
  return bytes(out)

class TerminalReplay:
 def __init__(self,seq=0):self.seq=seq
 def accept(self,frame,read,warn,geometry=None):
  n=frame.get('seq')
  if not isinstance(n,int) or isinstance(n,bool) or n<1:raise RuntimeError('Invalid terminal sequence')
  if n<=self.seq:return []
  frames=[]
  if n>self.seq+1:
   result=read(self.seq)
   recovered=result.get('frames',[])
   if not isinstance(recovered,list) or len(recovered)>4096:raise RuntimeError('Invalid replay frames')
   if result.get('outputGap'):warn()
   frames.extend(recovered)
  frames.append(frame)
  output=[];size=0
  for item in frames:
   number=item.get('seq')
   if not isinstance(number,int) or isinstance(number,bool) or number<1:raise RuntimeError('Invalid replay sequence')
   if number<=self.seq:continue
   if number>self.seq+1:warn();output.append(None)
   data=base64.b64decode(item['data'],validate=True);size+=len(data)
   if size>1048576:raise RuntimeError('Replay exceeds output limit')
   if geometry is not None:geometry(item)
   output.append(data);self.seq=number
  return output

def terminal_loop(conn,reader,send,receive,pending,sid,aid,epoch,role,seq=0,call=None):
 original=termios.tcgetattr(sys.stdin);resize=[True];modes=TerminalModes();replay=TerminalReplay(seq);last_geometry_warning=[None];escape=False
 def status():
  os.write(sys.stderr.fileno(),('\r\n[Agenux] Control: '+role+'; epoch='+str(epoch)+'; h: status; q: detach; Esc: return\r\n').encode())
 def resized(*_):resize[0]=True
 signal.signal(signal.SIGWINCH,resized)
 def interrupted(*_):raise KeyboardInterrupt()
 for sig in (signal.SIGTERM,signal.SIGHUP):signal.signal(sig,interrupted)
 def event(p):
  nonlocal epoch,role,seq
  v=p.get('params',{})
  if v.get('sessionId')!=sid:return True
  if p.get('method')=='terminal.control.changed' and v.get('epoch',-1)>=epoch:
   epoch=v['epoch'];next_role='control' if v.get('controllerAttachmentId')==aid else 'view'
   if next_role!=role:os.write(sys.stderr.fileno(),('\r\nControl: '+next_role+'\r\n').encode())
   if next_role=='control' and role!='control':resize[0]=True
   role=next_role
  if p.get('method')=='terminal.data':
   def gap():
    os.write(sys.stderr.fileno(),b'\r\nOutput gap; screen may need refresh.\r\n')
   def read(after):
    if call is None:return {'frames':[],'outputGap':True}
    return call('terminal.read',dict(sessionId=sid,attachmentId=aid,afterSeq=after))
   def geometry(frame):
    cols=frame.get('cols');rows=frame.get('rows')
    if cols is None and rows is None:return
    if type(cols) is not int or type(rows) is not int or not 1<=cols<=1000 or not 1<=rows<=500:raise RuntimeError('Invalid terminal geometry')
    size=os.get_terminal_size()
    mismatch=(cols,rows,size.columns,size.lines) if role=='view' and (cols,rows)!=(size.columns,size.lines) else None
    if mismatch is not None and mismatch!=last_geometry_warning[0]:
     os.write(sys.stderr.fileno(),('\r\nView requires '+str(cols)+' columns x '+str(rows)+' rows; resize your terminal for accurate display.\r\n').encode())
    last_geometry_warning[0]=mismatch
   for data in replay.accept(v,read,gap,geometry):
    if data is None:modes.buffer=b'';continue
    os.write(sys.stdout.fileno(),modes.feed(data))
  if p.get('method')=='terminal.exit':return False
  return True
 try:
  tty.setraw(sys.stdin.fileno())
  running=True
  while running:
   if resize[0]:
    resize[0]=False
    if role=='control':
     size=os.get_terminal_size();send('terminal.resize',dict(sessionId=sid,attachmentId=aid,epoch=epoch,cols=size.columns,rows=size.lines))
   if pending:running=event(pending.pop(0));continue
   ready,_,_=select.select([conn,sys.stdin],[],[],.2)
   if conn in ready:running=event(receive())
   if not running:break
   if sys.stdin in ready:
    data=os.read(sys.stdin.fileno(),4096)
    if not data:break
    forwarded=bytearray()
    for byte in data:
     if escape:
      escape=False
      if byte==ord('q'):running=False;break
      if byte in (ord('h'),29):escape=True;status()
      continue
     if byte==29:escape=True;status();continue
     if role=='control':forwarded.append(byte)
    if forwarded:send('terminal.input',dict(sessionId=sid,attachmentId=aid,epoch=epoch,data=base64.b64encode(forwarded).decode()))
 finally:
  termios.tcsetattr(sys.stdin,termios.TCSADRAIN,original)
  try:send('terminal.detach',dict(sessionId=sid,attachmentId=aid))
  except OSError:pass
  conn.close()

def ingress_uid(instance,path):
 import re
 if instance!='default' and not re.fullmatch(r'[a-z][a-z0-9-]{0,31}',instance):raise RuntimeError('Invalid instance')
 directory=os.path.join(os.path.realpath('/etc'),'agenux-endpoints')
 st=os.lstat(directory)
 if not stat.S_ISDIR(st.st_mode) or st.st_uid!=0 or st.st_mode&0o022:raise RuntimeError('Unsafe ingress identity directory')
 fd=os.open(os.path.join(directory,instance+'.json'),os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK)
 with os.fdopen(fd,'rb') as f:
  st=os.fstat(f.fileno())
  if not stat.S_ISREG(st.st_mode) or st.st_uid!=0 or st.st_mode&0o022 or st.st_size>4096:raise RuntimeError('Unsafe ingress identity')
  value=json.loads(f.read(4097))
 uid=value.get('serviceUid')
 if value.get('version')!=1 or value.get('instance')!=instance or value.get('socket')!=path or type(uid) is not int or uid<0:raise RuntimeError('Invalid ingress identity')
 return uid

def main():
 instance,action,*args=sys.argv[1:]
 if action=='external':
  if not args or args[0] not in ('list','attach'):raise SystemExit('Usage: agenux session external list|attach TARGET_ID [--control]')
  action='external-'+args.pop(0)
 if action not in ('new','list','attach','stop','discover','import','external-list','external-attach') or (action in ('new','list','discover','external-list') and args) or (action in ('attach','stop','import','external-attach') and (not args or len(args)>2 or len(args)==2 and (action not in ('attach','external-attach') or args[1]!='--control'))):
  raise SystemExit('Usage: agenux session new|list|attach ID [--control]|stop ID')
 path='/usr/local/var/run/agenux-subsystem'+('' if instance=='default' else '-'+instance)+'/service.sock'
 expected_uid=ingress_uid(instance,path)
 for p in (os.path.dirname(path),path):
  s=os.lstat(p)
  if s.st_uid!=expected_uid or stat.S_ISLNK(s.st_mode) or (p!=path and (not stat.S_ISDIR(s.st_mode) or s.st_mode&0o022)) or (p==path and not stat.S_ISSOCK(s.st_mode)):
   raise SystemExit('Unsafe public ingress')
 conn=socket.socket(socket.AF_UNIX);conn.connect(path)
 if sys.platform=='darwin':
  version,uid=struct.unpack('2I',conn.getsockopt(0,1,76)[:8])
  if version!=0:raise SystemExit('Unsupported ingress credentials')
 else:
  pid,uid,gid=struct.unpack('3i',conn.getsockopt(socket.SOL_SOCKET,socket.SO_PEERCRED,12))
 if uid!=expected_uid:raise SystemExit('Untrusted ingress peer')
 reader=conn.makefile('rb',buffering=0);counter=0;pending=[]
 def send(method,params,ident=None):
  packet=dict(jsonrpc='2.0',method=method,params=params)
  if ident is not None:packet['id']=ident
  conn.sendall((json.dumps(packet)+'\n').encode())
 def receive():
  line=reader.readline(1048577)
  if not line or len(line)>1048576:raise RuntimeError('A2X connection closed or oversized frame')
  return json.loads(line)
 def call(method,params):
  nonlocal counter
  counter+=1;ident=counter;send(method,params,ident)
  while True:
   p=receive()
   if p.get('id')==ident:
    if 'error' in p:raise RuntimeError('A2X request rejected: '+method)
    return p.get('result',{})
   pending.append(p)
 init=call('initialize',dict(version=1,tools=[]))
 if init.get('mfaRequired'):
  if not sys.stdin.isatty() or not sys.stderr.isatty():raise SystemExit('MFA requires a private interactive terminal')
  code=getpass.getpass('Instance '+instance+' MFA: ')
  try:call('auth.verify',dict(code=code))
  finally:code=None
 info=call('agent.info',{})
 if info.get('instanceName',instance)!=instance:raise SystemExit('Instance mismatch')
 if action=='discover':print(json.dumps(call('session.discover',{})));sys.exit(0)
 if action=='import':print(json.dumps(call('session.import',dict(candidateId=args[0]))));sys.exit(0)
 if action=='external-list':print(json.dumps(call('session.external.list',{})));sys.exit(0)
 if action=='list':print(json.dumps(call('session.list',{})));sys.exit(0)
 if action=='stop':print(json.dumps(call('session.stop',dict(sessionId=args[0]))));sys.exit(0)
 if not sys.stdin.isatty() or not sys.stdout.isatty():raise SystemExit('Interactive terminal required')
 if info.get('capabilities',{}).get('terminalMultiplex',{}).get('version')!=1:raise SystemExit('Multiplex terminal capability required')
 if action=='external-attach':
  result=call('session.external.attach',dict(targetId=args[0]));args[0]=result['sessionId']
 session=call('session.open',{}) if action=='new' else call('session.resume',dict(sessionId=args[0]))
 sid=session['sessionId'];size=os.get_terminal_size();mode='control' if action=='new' or '--control' in args else 'view'
 opened=call('terminal.open',dict(sessionId=sid,cols=size.columns,rows=size.lines,mode=mode,term=os.getenv('TERM','xterm-256color'),colorTerm=os.getenv('COLORTERM',''),noColor='NO_COLOR' in os.environ))
 aid=opened['attachmentId'];epoch=opened['epoch'];role=opened['role'];seq=0
 if mode=='control' and role!='control':
  changed=call('terminal.control.acquire',dict(sessionId=sid,attachmentId=aid,expectedEpoch=epoch,takeover=True));epoch=changed['epoch'];role=changed['role']
 if opened.get('outputGap'):print('Output replay has a gap; screen may need refresh.',file=sys.stderr)
 print('Session '+sid+' ('+role+'). Ctrl-]: local status/menu; then q: detach or Esc: return.',file=sys.stderr)
 terminal_loop(conn,reader,send,receive,pending,sid,aid,epoch,role,call=call)

if __name__=="__main__":main()
