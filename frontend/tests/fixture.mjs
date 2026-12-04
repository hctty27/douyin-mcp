import http from 'node:http'
import {readFileSync} from 'node:fs'
const assets=new URL('../../internal/webui/web/',import.meta.url)
const encode=s=>s.replaceAll('&','&amp;').replaceAll('"','&quot;').replaceAll('<','&lt;').replaceAll('>','&gt;')
const fixture={
 '/': ['home',null],
 '/docs':['docs',null],
 '/login':['login',{Page:'login',ReturnTo:'/account',Error:''}],
 '/account':['account',{Email:'test@example.com',CreatedAt:'2026-12-01',DouyinStatus:'未登录',DouyinExpiry:'—',CSRF:'test-csrf',BaseURL:'https://mcp.example.com',Clients:[],Tokens:[]}],
 '/login/qr':['douyin-login',{QR:'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jf2kAAAAASUVORK5CYII=',Expires:new Date(Date.now()+600000).toISOString(),CSRF:'test-csrf',UserMode:true}],
 '/upload/test':['upload',{Kind:'Video',Accept:'.mp4',MaxBytes:1024,MaxHuman:'1 KB',ChunkBytes:4}],
 '/approve/test':['approval',{Operation:'comment.create',Summary:'Test operation',UserMode:true,UserEmail:'test@example.com',CSRF:'test-csrf'}],
 '/oauth/authorize':['oauth-consent',{RequestID:'request-test',CSRF:'test-csrf',UserCSRF:'user-test',UserEmail:'test@example.com',LegacyOwner:false,ClientName:'Test AI',Scope:'mcp',RedirectURI:'https://example.com/callback'}]
}
http.createServer((req,res)=>{
 const path=new URL(req.url,'http://localhost').pathname
 if(path==='/portal-assets/app.js'||path==='/portal-assets/app.css'){const file=path.split('/').pop();res.setHeader('Content-Type',file.endsWith('.js')?'text/javascript':'text/css');return res.end(readFileSync(new URL(file,assets)))}
 const entry=fixture[path];if(!entry){res.statusCode=404;return res.end()}
 const [page,view]=entry
 res.setHeader('Content-Type','text/html; charset=utf-8')
 res.setHeader('Content-Security-Policy',"default-src 'none'; script-src 'self'; style-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"+(page==='douyin-login'?"; img-src data:; connect-src 'self'":page==='upload'?"; connect-src 'self'":""))
 res.end('<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/portal-assets/app.css"><div id="root" data-base="https://mcp.example.com" data-page="'+page+'" data-view="'+encode(JSON.stringify(view))+'"></div><script type="module" src="/portal-assets/app.js"></script></html>')
}).listen(4178,'127.0.0.1')
