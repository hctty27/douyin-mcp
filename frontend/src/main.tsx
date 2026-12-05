import { createRoot } from 'react-dom/client'
import { ArrowUpRight, BookOpen, Check, ChevronRight, Copy, Fingerprint, KeyRound, Link2, ShieldCheck, Workflow } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { ButtonLink } from './components/ui/button'
import './index.css'
import { Auth, Account } from './account'
import { Admin } from './admin'
import { OAuthConsent, Approval } from './consent'
import { DouyinLogin, Upload } from './transfer'

const root = document.getElementById('root')
if (!root) throw new Error('Missing root')
const base = root.dataset.base || window.location.origin
const endpoint = base.replace(/\/$/, '') + '/mcp'
const page = root.dataset.page || (window.location.pathname === '/docs' ? 'docs' : 'home')
const docs = page === 'docs'
const view = JSON.parse(root.dataset.view || 'null')

function CopyBox({value, label}: {value: string; label: string}) {
  const [copied, setCopied] = useState(false)
  const [failed, setFailed] = useState(false)
  async function copy() {
    try { await navigator.clipboard.writeText(value); setCopied(true); setFailed(false) }
    catch { setCopied(false); setFailed(true) }
  }
  return <div className="rounded-xl border border-border bg-card p-4">
    <div className="flex items-center justify-between gap-2"><span className="text-xs font-semibold tracking-widest text-muted">{label}</span><button type="button" onClick={copy} className="inline-flex items-center gap-2 rounded-md px-2 py-2 text-sm hover:bg-white/10" aria-label="复制内容">{copied ? <Check size={16}/> : <Copy size={16}/>} {copied ? '已复制' : '复制'}</button></div>
    <pre className="mt-2 overflow-x-auto whitespace-pre-wrap break-all text-sm leading-6 text-primary">{value}</pre>
    <p className="sr-only" role="status">{copied ? '已复制到剪贴板' : ''}</p>{failed && <p role="alert" className="mt-2 text-sm text-muted">复制失败，请手动选择内容。</p>}
  </div>
}
function Header() {
  return <header className="border-b border-border"><nav aria-label="主导航" className="mx-auto flex max-w-6xl flex-wrap items-center justify-between gap-3 px-5 py-4">
    <a href="/" className="flex items-center gap-3 font-bold"><span className="grid size-9 place-items-center rounded-xl bg-primary font-black text-black">D.</span> Douyin MCP</a>
    <div className="flex flex-wrap items-center gap-3 text-sm"><a className="text-muted hover:text-foreground" href="/docs" aria-current={docs ? 'page' : undefined}>接入指南</a><a className="text-muted hover:text-foreground" href="/login">登录</a><ButtonLink href="/register">注册 <ArrowUpRight size={16}/></ButtonLink></div>
  </nav></header>
}
function Card({title, children, icon}: {title:string; children:ReactNode; icon:ReactNode}) {
  return <article className="rounded-2xl border border-border bg-card p-5"><div className="mb-4 text-primary">{icon}</div><h3 className="mb-2 font-semibold">{title}</h3><p className="text-sm leading-7 text-muted">{children}</p></article>
}
function Home() {
  return <main className="mx-auto max-w-6xl px-5 pb-20">
    <section className="max-w-3xl py-16 sm:py-24"><p className="mb-5 text-xs font-semibold tracking-[.2em] text-primary">REMOTE MCP · SELF-HOSTED</p><h1 className="text-4xl leading-tight font-bold tracking-tight sm:text-7xl">一个抖音账号，<br/><span className="text-primary">连接所有 AI。</span></h1><p className="mt-6 max-w-2xl text-base leading-8 text-muted sm:text-lg">统一连接支持远程 MCP 的 AI 助手。账号权限、授权连接和调用审计由你掌控。</p><div className="my-8 flex flex-wrap gap-3"><ButtonLink href="/account">我的账号 <ArrowUpRight size={18}/></ButtonLink><ButtonLink variant="outline" href="/docs"><BookOpen size={17}/> 接入指南</ButtonLink></div><CopyBox label="STREAMABLE HTTP ENDPOINT" value={endpoint}/></section>
    <section className="mb-16"><h2 className="mb-2 text-2xl font-bold">统一接入 AI 客户端</h2><p className="mb-6 text-muted">按客户端支持的 OAuth 或 Bearer Token 认证方式配置，具体可用性以实际客户端为准。</p><div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">{['ChatGPT','Gemini','Claude','QwenWork','豆包工作','Cursor / Codex'].map(name => <Card key={name} title={name} icon={<Link2 size={22}/>}>远程 MCP 连接 · 按客户端配置</Card>)}</div></section>
    <section><h2 className="mb-6 text-2xl font-bold">权限与安全</h2><div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4"><Card title="账号级权限" icon={<Fingerprint/>}>独立抖音账号，共享账号级授权策略。</Card><Card title="多种认证" icon={<KeyRound/>}>OAuth 与命名 Bearer Token。</Card><Card title="独立撤销" icon={<Workflow/>}>分别管理和撤销客户端连接。</Card><Card title="审批与审计" icon={<ShieldCheck/>}>写入操作保留独立审批及审计机制。</Card></div></section>
  </main>
}
function Docs() {
  const config = JSON.stringify({mcpServers:{'douyin-mcp':{type:'streamable-http',url:endpoint,headers:{Authorization:'Bearer YOUR_TOKEN'}}}},null,2)
  return <main className="mx-auto max-w-3xl px-5 py-12 sm:py-16"><p className="mb-4 text-xs font-semibold tracking-widest text-primary">DOCUMENTATION</p><h1 className="mb-4 text-4xl font-bold">连接你的 AI 助手</h1><p className="mb-8 text-muted">根据客户端支持的认证方式建立连接。</p><CopyBox label="STREAMABLE HTTP" value={endpoint}/>
    <section className="mt-10 space-y-4"><h2 className="text-xl font-bold">OAuth 客户端</h2><p className="leading-7 text-muted">在支持远程 MCP 的客户端中添加服务地址，按浏览器提示完成授权。服务支持 OAuth 2.1 授权码与 PKCE。</p></section>
    <section className="mt-10 space-y-4"><h2 className="text-xl font-bold">Bearer Token 客户端</h2><p className="leading-7 text-muted">在个人控制台创建命名令牌，在支持自定义 HTTP Header 的客户端中设置 Authorization。以下为配置示例，客户端具体格式可能不同。</p><CopyBox label="JSON CONFIG" value={config}/></section>
    <section className="mt-10 space-y-4"><h2 className="text-xl font-bold">权限与令牌安全</h2><p className="leading-7 text-muted">所有已认证用户均可使用自己抖音账号的业务工具，无需配置工具权限。业务写入仍须在支持的 AI 客户端中逐项审批。令牌只在创建时显示一次，请勿公开；泄露时及时撤销。</p><ButtonLink href="/account">打开控制台 <ChevronRight size={17}/></ButtonLink></section>
  </main>
}
createRoot(root).render(<><Header/>{page === 'admin' || page === 'admin-login' || page === 'audit' ? <Admin view={view}/> : page === 'oauth-consent' ? <OAuthConsent view={view}/> : page === 'approval' ? <Approval view={view}/> : page === 'douyin-login' ? <DouyinLogin view={view}/> : page === 'upload' ? <Upload view={view}/> : page === 'account' ? <Account view={view}/> : page === 'login' || page === 'register' ? <Auth view={view}/> : docs ? <Docs/> : <Home/>}<footer className="border-t border-border"><div className="mx-auto max-w-6xl px-5 py-6 text-xs text-muted">Douyin MCP · 自托管远程连接服务</div></footer></>)
