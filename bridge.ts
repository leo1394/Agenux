import {request} from 'node:http';

function terminalHeaders() {
  return process.env.AGENUX_TOOL_TOKEN?{authorization:'Bearer '+process.env.AGENUX_TOOL_TOKEN}:{};
}

function invokeTerminalTool(tool, args) {
  return new Promise((resolve,reject)=>{
    const req=request({socketPath:process.env.AGENUX_TOOL_SOCKET,path:'/tool',method:'POST',
      headers:{'content-type':'application/json',...terminalHeaders()}},response=>{
      let body='';
      response.setEncoding('utf8');
      response.on('data',part=>{body+=part});
      response.on('error',reject);
      response.on('end',()=>{
        if (response.statusCode!==200) return reject(Error('Client tool unavailable'));
        try {resolve(JSON.parse(body))} catch(error) {reject(error)}
      });
    });
    req.on('error',reject);
    req.end(JSON.stringify({name:tool.name,arguments:args}));
  });
}

function reportTerminalReady() {
  return new Promise<void>((resolve,reject)=>{
    const req=request({socketPath:process.env.AGENUX_TOOL_SOCKET,path:'/ready',method:'POST',headers:terminalHeaders()},response=>{
      response.resume();
      response.on('error',reject);
      response.on('end',()=>response.statusCode===200?resolve():reject(Error('Terminal readiness unavailable')));
    });
    req.setTimeout(5000,()=>req.destroy(Error('Terminal readiness timeout')));
    req.on('error',reject);req.end();
  });
}

// Explicitly loaded by Pi. Registered tools use the current task's client connection.
export default function bridge(pi) {
  if(process.env.AGENUX_TOOL_SOCKET)pi.on('session_start',async()=>{await reportTerminalReady()});
  for (const tool of JSON.parse(process.env.AGENUX_TOOLS || '[]')) {
    pi.registerTool({
      name: tool.name, label: tool.name, description: tool.description, parameters: tool.inputSchema,
      async execute(_id, args, _signal, _update, ctx) {
        if (process.env.AGENUX_TOOL_SOCKET) {
          const result=await invokeTerminalTool(tool,args);
          if (result.isError) throw Error('Client tool failed');
          return {content:result.content,details:{}};
        }
        const reply = await ctx.ui.input('agenux:clientTool.call', JSON.stringify({name:tool.name,arguments:args}));
        if (!reply) throw Error('Client tool unavailable');
        const result = JSON.parse(reply);
        if (result.isError) throw Error('Client tool failed');
        return {content:result.content,details:{}};
      }
    });
  }
}
