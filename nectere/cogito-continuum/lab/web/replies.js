// Prepare every node before reading the clock. Audio buffers can have very
// different lead-in silence, even for the same sentence in different voices.
export function playReplies(ctx,buffers){
 const count=buffers.length
 if(!count)throw Error('No spoken replies available.')
 let output=ctx.destination
 if(count>1){
  const level=ctx.createGain(),limiter=ctx.createDynamicsCompressor()
  level.gain.value=1/Math.sqrt(count)
  limiter.threshold.value=-8
  limiter.knee.value=4
  limiter.ratio.value=16
  limiter.attack.value=.002
  limiter.release.value=.14
  level.connect(limiter)
  limiter.connect(output)
  output=level
 }
 const tracks=buffers.map((buffer,i)=>{
  const player=ctx.createBufferSource()
  player.buffer=buffer
  if(count>1&&ctx.createStereoPanner){
   const pan=ctx.createStereoPanner()
   pan.pan.value=.8*(2*i/(count-1)-1)
   player.connect(pan)
   pan.connect(output)
  }else player.connect(output)
  const sample=buffer.getChannelData(0).findIndex(x=>Math.abs(x)>.01)
  const onset=Math.max(0,sample/buffer.sampleRate)
  const end=new Promise(resolve=>{
   player.onended=()=>{player.disconnect();resolve()}
  })
  return {player,onset,end}
 })
 // Keep up to 12 ms of each leading consonant. Delay only tracks with
 // less lead-in so the first audible samples line up on the same clock.
 const lead=count>1 ? .012 : Math.min(.012,tracks[0].onset)
 const start=ctx.currentTime+(count>1 ? .012 : 0)
 for(const {player,onset} of tracks){
  player.start(start+Math.max(0,lead-onset),Math.max(0,onset-lead))
 }
 return {
  delay:Math.max(0,start+lead-ctx.currentTime)*1000,
  done:Promise.all(tracks.map(t=>t.end)),
  stop(){for(const {player} of tracks)player.stop()}
 }
}
