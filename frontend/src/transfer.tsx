import {useEffect,useState,useRef,type ReactNode} from 'react'
const button='w-full rounded-lg bg-primary px-4 py-3 font-semibold text-black disabled:opacity-50'
function Shell({title,children}:{title:string;children:ReactNode}){return <main className="mx-auto max-w-lg px-5 py-12"><section className="space-y-5 rounded-2xl border border-border bg-card p-6"><h1 className="text-2xl font-bold">{title}</h1>{children}</section></main>}
type QRView={QR:string;Expires:string;Error:string;CSRF:string;Success:boolean;UserMode:boolean}
export function DouyinLogin({view:v}:{view:QRView}){
 const [left,setLeft]=useState(()=>Math.max(0,Math.ceil((Date.parse(v.Expires)-Date.now())/1000)||0))
 const [running,setRunning]=useState(false)
 const [done,setDone]=useState(false)
 const [status,setStatus]=useState('等待扫码确认')
 useEffect(()=>{if(!v.QR||done)return;const timer=window.setInterval(()=>setLeft(Math.max(0,Math.ceil((Date.parse(v.Expires)-Date.now())/1000)||0)),1000);return()=>clearInterval(timer)},[v.QR,v.Expires,done])
 useEffect(()=>{if(!v.QR||done||running||left>0)return;setDone(true);setStatus('二维码已过期，请重新发起登录。')},[v.QR,done,running,left])
 useEffect(()=>{
  if(!running||done)return
  const controller=new AbortController();let timer:number|undefined
  const finish=(message:string)=>{setStatus(message);setDone(true);setRunning(false)}
  const poll=async()=>{
   let delay=5
   try{
    const res=await fetch(location.pathname+'/poll',{method:'POST',credentials:'same-origin',cache:'no-store',headers:{'X-CSRF-Token':v.CSRF},signal:controller.signal})
    if(controller.signal.aborted)return
    if(res.status===410){finish('登录链接已失效，请重新发起登录。');return}
    if(res.status===401||res.status===403){finish('浏览器授权已失效，请重新发起登录。');return}
    const data=await res.json()
    if(controller.signal.aborted)return
    if(data.status==='success'){finish('登录成功！请返回 AI 客户端查询账号信息。');return}
    delay=Math.max(3,Number(data.retry_after_seconds)||5)
    setStatus(data.status==='retry'?'暂时无法确认，正在重试…':'等待抖音确认，正在自动检测…')
   }catch{if(controller.signal.aborted)return;setStatus('网络暂时不可用，正在重试…')}
   if(Date.now()>=Date.parse(v.Expires)){finish('二维码有效期已结束，请核对登录状态。');return}
   timer=window.setTimeout(poll,delay*1000)
  }
  void poll()
  return()=>{controller.abort();clearTimeout(timer)}
 },[running,done,v.CSRF,v.Expires])
 if(v.Success)return <Shell title="抖音账号授权"><p>当前账号已经登录。请返回 AI 客户端查询账号状态。</p></Shell>
 if(v.QR)return <Shell title="抖音账号授权"><p>使用抖音 App 扫一扫，在手机上确认授权。</p><p className="text-sm text-muted">官方 CLI 将申请默认权限（包括 AI 分身权限），写入须另行批准。<a className="text-primary" href="https://lf3-cdn-tos.draftstatic.com/obj/ies-hotsoon-draft/microapp/86028a46-aa98-44d8-96eb-7b6add11cbe9.html" target="_blank" rel="noopener noreferrer">官方使用说明</a></p>{!done&&<img className="mx-auto w-full max-w-64 rounded-lg bg-white p-2" src={v.QR} alt="抖音登录二维码"/>}<p role="status">{status}</p>{!done&&<><button className={button} disabled={running} onClick={()=>setRunning(true)}>已扫码，开始检测</button><p className="text-sm text-muted">二维码剩余 {left} 秒</p></>}</Shell>
 return <Shell title="抖音账号授权"><p>{v.UserMode?'当前邮箱账号已登录，点击下方获取官方抖音二维码。':'验证服务器管理密码后获取二维码。请勿在 AI 聊天中输入密码。'}</p>{v.Error&&<p role="alert" className="text-red-300">{v.Error}</p>}<form method="post" className="space-y-4">{v.UserMode?<input type="hidden" name="csrf" value={v.CSRF}/>:<label className="block">管理密码<input className="mt-2 w-full rounded-lg border border-border bg-background p-3" name="password" type="password" autoComplete="current-password" required/></label>}<button className={button} type="submit">{v.UserMode?'获取二维码':'验证并获取二维码'}</button></form><p className="text-xs text-muted">临时私人链接，仅供当前用户使用。</p></Shell>
}
type UploadView={Kind:string;Accept:string;MaxBytes:number;MaxHuman:string;ChunkBytes:number}
type UploadData={uploaded_bytes?:number;complete?:boolean;upload_id?:string;error?:string}
export function Upload({view:v}:{view:UploadView}){
 const [file,setFile]=useState<File|null>(null),[busy,setBusy]=useState(false),[progress,setProgress]=useState(0),[status,setStatus]=useState('请选择文件'),[result,setResult]=useState('')
 const active=useRef(false)
 const abort=useRef<AbortController|null>(null)
 useEffect(()=>()=>abort.current?.abort(),[])
 async function upload(){
  if(!file||active.current||result)return
  if(file.size<=0||file.size>v.MaxBytes){setStatus('文件大小不符合限制');return}
  active.current=true;setBusy(true);setStatus('正在准备上传…')
  const controller=new AbortController();abort.current=controller
  const base=location.pathname.replace(/\/$/,'')
  async function request(path:string,options:RequestInit={}):Promise<UploadData>{
   const res=await fetch(base+path,{...options,cache:'no-store',credentials:'same-origin',signal:controller.signal})
   const data:UploadData=await res.json().catch(()=>({}))
   if(!res.ok)throw new Error(data.error||'HTTP '+res.status)
   return data
  }
  function offset(data:UploadData){const n=data.uploaded_bytes??0;if(!Number.isSafeInteger(n)||n<0||n>file!.size)throw new Error('上传偏移无效');return n}
  try{
   let pos=offset(await request('/init',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({name:file.name,size:file.size})}))
   while(pos<file.size){
    let attempts=0
    while(pos<file.size){
     try{const next=offset(await request('/chunk',{method:'PUT',headers:{'Upload-Offset':String(pos)},body:file.slice(pos,Math.min(pos+v.ChunkBytes,file.size))}));if(next<=pos)throw new Error('上传未推进');pos=next;break}
     catch(err){if(controller.signal.aborted||++attempts>3)throw err;pos=offset(await request('/status'));setStatus('连接中断，继续上传…')}
    }
    setProgress(Math.floor(pos/file.size*100));setStatus('已上传 '+(pos/file.size*100).toFixed(1)+'%')
   }
   const final=await request('/status');if(!final.complete||!final.upload_id)throw new Error('文件尚未完成上传')
   setProgress(100);setResult(final.upload_id);setStatus('上传完成，请返回 AI 客户端继续操作。')
  }catch(err){if(!controller.signal.aborted)setStatus('上传失败：'+(err instanceof Error?err.message:'未知错误')+'。链接有效时可重试。')}
  finally{active.current=false;if(!controller.signal.aborted)setBusy(false)}
 }
 return <Shell title={'安全上传 · '+v.Kind}><p className="text-sm text-muted">一次性链接 · 30 分钟 · 最大 {v.MaxHuman}。支持分块上传和断点续传。</p><label className="block text-sm">选择文件<input className="mt-3 block w-full text-sm" type="file" accept={v.Accept} disabled={busy||!!result} onChange={e=>setFile(e.target.files?.[0]||null)}/></label><button className={button} disabled={busy||!file||!!result} onClick={()=>void upload()}>安全上传</button><progress className="w-full" max={100} value={progress}/><p role="status">{status}</p>{result&&<p className="break-all text-primary">Upload ID: {result}</p>}</Shell>
}
