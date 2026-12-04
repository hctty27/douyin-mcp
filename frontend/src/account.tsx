import { type ReactNode } from 'react'

const input = 'w-full rounded-lg border border-border bg-background px-3 py-2.5 text-sm'
const button = 'rounded-lg bg-primary px-4 py-2.5 text-sm font-semibold text-black hover:bg-emerald-200'
const danger = 'rounded-lg border border-red-800 px-3 py-2 text-sm text-red-300 hover:bg-red-950'
type AuthView = { Page: string; Error: string; ReturnTo: string }
type Client = { ID: string; Name: string; CreatedAt: string; Status: string }
type Token = { ID: string; Name: string; CreatedAt: string; ExpiresAt: string }
type AccountView = { Email: string; CreatedAt: string; DouyinStatus: string; DouyinExpiry: string; CSRF: string; BaseURL: string; NewToken: string; NewTokenName: string; CanWrite: boolean; CanAvatar: boolean; Clients: Client[] | null; Tokens: Token[] | null }

export function Auth({view}: {view: AuthView}) {
  const register = view.Page === 'register'
  const other = register ? '/login' : '/register'
  const destination = other + '?return_to=' + encodeURIComponent(view.ReturnTo || '/account')
  return <main className="mx-auto max-w-md px-5 py-16"><section className="rounded-2xl border border-border bg-card p-6 sm:p-8">
    <h1 className="text-2xl font-bold">{register ? '创建账号' : '登录 Douyin MCP'}</h1>
    <p className="my-4 text-sm leading-6 text-muted">{register ? '使用邮箱和密码注册，无需邮箱验证码。' : '使用已注册的邮箱和密码登录。'}</p>
    {view.Error && <p role="alert" className="my-3 rounded-lg border border-red-800 p-3 text-sm text-red-300">{view.Error}</p>}
    <form className="space-y-4" action={register ? '/register' : '/login'} method="post">
      <input type="hidden" name="return_to" value={view.ReturnTo}/>
      <label className="block text-sm">邮箱<input className={input+' mt-2'} type="email" name="email" autoComplete="email" maxLength={254} required/></label>
      <label className="block text-sm">密码<input className={input+' mt-2'} type="password" name="password" minLength={12} maxLength={128} autoComplete={register ? 'new-password' : 'current-password'} required/></label>
      <button className={button+' w-full'} type="submit">{register ? '注册并登录' : '登录'}</button>
    </form>
    <p className="mt-5 text-sm text-muted">{register ? '已有账号？' : '还没有账号？'} <a className="text-primary" href={destination}>{register ? '立即登录' : '创建账号'}</a></p>
    <p className="mt-4 text-xs leading-6 text-muted">当前不提供邮箱验证及自助找回密码。</p>
  </section></main>
}
function Panel({title, children}: {title:string; children:ReactNode}) {
  return <section className="space-y-4 rounded-2xl border border-border bg-card p-5"><h2 className="text-lg font-bold">{title}</h2>{children}</section>
}
function CSRF({value}: {value:string}) { return <input type="hidden" name="csrf" value={value}/> }
function Revoke({csrf, id, kind}: {csrf:string; id:string; kind:'clients'|'tokens'}) {
  const label = kind === 'clients' ? '撤销连接' : '撤销令牌'
  return <form action={'/account/'+kind+'/revoke'} method="post" onSubmit={event=>{if (!window.confirm('确认'+label+'？此操作不可撤回。')) event.preventDefault()}}>
    <CSRF value={csrf}/><input type="hidden" name={kind==='clients'?'client_id':'token_id'} value={id}/><input type="hidden" name="confirm" value="yes"/><button className={danger} type="submit">{label}</button>
  </form>
}
export function Account({view:v}: {view:AccountView}) {
  return <main className="mx-auto max-w-4xl space-y-5 px-5 py-10">
    <div className="flex flex-wrap items-center justify-between gap-4"><div><h1 className="text-3xl font-bold">我的账号</h1><p className="mt-2 break-all text-sm text-muted">{v.Email} · 注册于 {v.CreatedAt}</p></div><form method="post" action="/logout"><CSRF value={v.CSRF}/><button className="rounded-lg border border-border px-4 py-2 text-sm" type="submit">退出登录</button></form></div>
    <Panel title="抖音账号"><div className="grid gap-3 sm:grid-cols-2"><div className="rounded-lg bg-background p-4"><p className="text-xs text-muted">授权状态</p><p className="mt-2 font-semibold">{v.DouyinStatus}</p></div><div className="rounded-lg bg-background p-4"><p className="text-xs text-muted">凭证有效期</p><p className="mt-2 break-all font-semibold">{v.DouyinExpiry}</p></div></div><form method="post" action="/account/douyin-login"><CSRF value={v.CSRF}/><button className={button} type="submit">连接 / 重新登录抖音</button></form><p className="text-sm text-muted">每个用户的抖音凭据、上传空间和操作记录独立隔离。</p></Panel>
    <Panel title="工具权限"><form className="space-y-4" action="/account/permissions" method="post"><CSRF value={v.CSRF}/><input type="hidden" name="permission" value="read"/><div className="grid gap-3 text-sm sm:grid-cols-2"><label><input type="checkbox" checked disabled/> 只读查询（始终允许）</label><label><input type="checkbox" name="permission" value="write" defaultChecked={v.CanWrite}/> 评论、回复和投稿</label><label><input type="checkbox" name="permission" value="avatar" defaultChecked={v.CanAvatar}/> AI 分身 / 高代码分身</label><p className="text-muted">CLI 维护仅限管理员</p></div><p className="text-sm text-muted">开启写入后，仍需通过独立网页逐项审批。</p><button className={button} type="submit">保存权限</button></form></Panel>
    <Panel title="AI 客户端连接">{(v.Clients||[]).length===0 && <p className="text-sm text-muted">尚无连接，请从 AI 客户端添加 MCP 服务并授权。</p>}{(v.Clients||[]).map(c=><div key={c.ID} className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4"><div><p className="break-all font-semibold">{c.Name}</p><p className="text-sm text-muted">{c.CreatedAt} · {c.Status}</p></div>{c.Status!=='已撤销' && <Revoke kind="clients" id={c.ID} csrf={v.CSRF}/>}</div>)}</Panel>
    <Panel title="Bearer Token"><p className="text-sm text-muted">令牌仅属于当前用户，数据库仅保存哈希。</p>{v.NewToken && <div className="rounded-lg border border-primary p-4"><p className="font-semibold">新令牌（只显示一次，请立即复制）</p><p className="text-sm text-muted">{v.NewTokenName}</p><code className="mt-2 block break-all text-primary">{v.NewToken}</code></div>}
      <form method="post" action="/account/tokens/create" className="grid items-end gap-3 sm:grid-cols-[1fr_140px_auto]"><CSRF value={v.CSRF}/><label className="text-sm">连接名称<input className={input+' mt-2'} name="name" maxLength={80} placeholder="例如 QwenWork" required/></label><label className="text-sm">有效期<select className={input+' mt-2'} name="days" defaultValue="90">{[30,90,180,365].map(d=><option key={d} value={d}>{d} 天</option>)}</select></label><button type="submit" className={button}>生成令牌</button></form>
      {(v.Tokens||[]).length===0 && <p className="text-sm text-muted">当前没有自定义令牌。</p>}{(v.Tokens||[]).map(t=><div key={t.ID} className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4"><div><p className="break-all font-semibold">{t.Name}</p><p className="text-sm text-muted">创建：{t.CreatedAt} · 到期：{t.ExpiresAt}</p></div><Revoke kind="tokens" id={t.ID} csrf={v.CSRF}/></div>)}</Panel>
    <Panel title="MCP 服务地址"><code className="block break-all text-sm text-primary">{v.BaseURL}/mcp</code><a className="text-sm text-primary" href="/docs">接入指南</a></Panel>
    <p className="text-xs text-muted">邮箱未验证，当前版本不提供自助找回密码。</p>
  </main>
}
