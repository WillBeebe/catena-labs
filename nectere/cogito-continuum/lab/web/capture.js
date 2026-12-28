import {SpeechPCM,pcm16} from './pcm.js'

const frameSamples=320 // 20 ms of 16 kHz mono PCM
const modules=new WeakMap()

// A delayed response describes an older part of the utterance. Let the
// recognizer catch up before using an endpoint. A short word can need a
// final decode even when there is no interim text yet. Manual mode is 0.
export function atEndpoint(packet,pauseMs,capturedMs){
 if(!pauseMs||!packet.voiced||capturedMs-packet.audioMs>320)return false
 const wait=packet.transcript?.trim()?pauseMs:Math.max(1200,pauseMs)
 return packet.quiet>=wait
}

// Loading the processor does not open a microphone. A cold, slow download
// must never leave a granted microphone disconnected for the first word.
export function prepareCapture(ctx){
 if(modules.has(ctx))return modules.get(ctx)
 const state={loaded:false}
 state.ready=(async()=>{
  if(!ctx.audioWorklet||!globalThis.AudioWorkletNode)return
  await ctx.audioWorklet.addModule('./mic.js')
  state.loaded=true
 })().catch(()=>{})
 modules.set(ctx,state)
 return state
}

// Keep one native-rate context for input and output. Start both permission
// and resume inside the user's tap and release even a late permission grant.
function capture(ctx,onFrame,fail){
 let stream,source,node,watchdog,stopped=false,started=false
 function detach(){
  if(!node)return
  if(node.port){node.port.onmessage=null;node.onprocessorerror=null}
  else node.onaudioprocess=null
  source.disconnect()
  node.disconnect()
  node=null
 }
 function stop(){
  if(stopped)return
  stopped=true
  clearTimeout(watchdog)
  stream?.getTracks().forEach(track=>{track.onended=null;track.stop()})
  detach()
 }
 function error(reason){
  if(stopped)return
  stop()
  fail(reason)
 }
 function watch(){
  clearTimeout(watchdog)
  watchdog=setTimeout(()=>{
   if(!started&&node?.port&&ctx.createScriptProcessor){fallback();return}
   error(Error(started?'Microphone audio stopped. Check the input and try again.':'The microphone opened but sent no audio. Check the input and try again.'))
  },!started&&node?.port&&ctx.createScriptProcessor?200:3000)
 }
 function frame(data){
  if(stopped)return
  started=true
  watch()
  onFrame(data)
 }
 function connect(){
  source.connect(node)
  node.connect(ctx.destination)
 }
 // Some browsers expose AudioWorklet but cannot load the module or start
 // its processor. Use the same PCM converter and frame size in either path.
 function fallback(){
  if(stopped)return
  if(started){error(Error('Microphone processing stopped. Please repeat the turn.'));return}
  detach()
  try{
   if(!ctx.createScriptProcessor)throw Error()
   node=ctx.createScriptProcessor(512,1,1)
   let block=new Int16Array(frameSamples),n=0
   const converter=new SpeechPCM(ctx.sampleRate,v=>{
    block[n++]=pcm16(v)
    if(n===frameSamples){frame(block);block=new Int16Array(frameSamples);n=0}
   })
   node.onaudioprocess=e=>{
    e.outputBuffer.getChannelData(0).fill(0)
    converter.push(e.inputBuffer.getChannelData(0))
   }
   connect()
   watch()
  }catch{error(Error('Microphone processing is unavailable in this browser. Open the lab in Safari or Chrome.'))}
 }
 async function start(){
  if(!navigator.mediaDevices?.getUserMedia)throw Error('Microphone unavailable. Open the lab over HTTPS or use an example.')
  const module=prepareCapture(ctx)
  ctx.resume().catch(error)
  const input=await navigator.mediaDevices.getUserMedia({audio:{channelCount:1,echoCancellation:true,noiseSuppression:true,autoGainControl:true}})
  if(stopped){input.getTracks().forEach(track=>track.stop());return}
  stream=input
  const track=input.getAudioTracks()[0]
  if(!track||track.readyState==='ended')throw Error('No live microphone input. Check your microphone and try again.')
  track.onended=()=>error(Error('Microphone disconnected. Reconnect and try again.'))
  watch()
  if(!ctx.createScriptProcessor)await module.ready
  if(stopped)return
  source=ctx.createMediaStreamSource(stream)
  if(!module.loaded){fallback();return}
  try{
   node=new AudioWorkletNode(ctx,'pcm',{channelCount:1,channelCountMode:'explicit'})
   node.port.onmessage=e=>frame(e.data)
   node.onprocessorerror=fallback
   connect()
   watch()
  }catch{fallback()}
 }
 start().catch(error)
 return stop
}

// Record immediately. Opening a remote recognition stream can take longer
// than the first word. Buffer packets in memory until that request returns.
export function recordMicrophone(ctx,open,onFrame){
 let out,opening,stop,finish,cancel,settled=false
 let count=0,pos=0,group=new Int16Array(4*frameSamples),hasSignal=false
 const pending=[]
 function enqueue(packet){
  if(out)out.push(packet)
  else pending.push(packet)
 }
 const recording=new Promise((resolve,reject)=>{
  cancel=reason=>{
   if(settled)return
   settled=true
   stop()
   pending.length=0
   reject(reason||Error('Cancelled'))
  }
  finish=()=>{
   if(settled)return
   if(!count||!hasSignal){cancel(Error('No microphone signal. Check your input or unmute it and try again.'));return}
   settled=true
   stop()
   if(pos)enqueue(group.slice(0,pos))
   resolve()
  }
  stop=capture(ctx,data=>{
   if(!count){
    opening=open().then(stream=>{
     out=stream
     for(const packet of pending)out.push(packet)
     pending.length=0
    })
    opening.catch(cancel)
   }
   count++
   if(!hasSignal)hasSignal=data.some(v=>v!==data[0])
   onFrame(data,count*20,hasSignal)
   group.set(data,pos)
   pos+=data.length
   if(pos===group.length){enqueue(group);group=new Int16Array(group.length);pos=0}
   if(count===2996)finish()
  },cancel)
 })
 // If stopped during /start, wait for its stream ID so the caller can
 // discard that stream. Only a successful recording may reach /finish.
 const done=recording.finally(()=>opening).then(()=>out)
 return {done,cancel,finish}
}
