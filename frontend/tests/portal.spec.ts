import {test,expect} from '@playwright/test'
test('public pages render at mobile width',async({page})=>{
 await page.setViewportSize({width:375,height:812})
 await page.goto('/')
 await expect(page.getByRole('heading',{level:1})).toContainText('一个抖音账号')
 await expect(page.getByRole('link',{name:'接入指南'}).first()).toBeVisible()
 await page.goto('/docs')
 await expect(page.getByRole('heading',{level:1})).toContainText('连接你的 AI 助手')
 expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(375)
})
test('login and account keep form routing and CSRF',async({page})=>{
 await page.goto('/login')
 await expect(page.locator('form[action="/login"] input[name="return_to"]')).toHaveValue('/account')
 await expect(page.locator('input[name="password"]')).toHaveAttribute('type','password')
 await page.goto('/account')
 await expect(page.getByRole('heading',{name:'我的账号'})).toBeVisible()
 await expect(page.locator('form[action="/account/permissions"]')).toHaveCount(0)
 await expect(page.locator('form[action="/account/douyin-login"] input[name="csrf"]')).toHaveValue('test-csrf')
})
test('explicit approval form and OAuth form retain security fields',async({page})=>{
 await page.goto('/approve/test')
 await expect(page.getByText('Test operation')).toBeVisible()
 await expect(page.locator('input[name="csrf"]')).toHaveValue('test-csrf')
 await expect(page.getByRole('button',{name:'确认此操作'})).toBeVisible()
 await page.goto('/oauth/authorize')
 await expect(page.locator('input[name="user_csrf"]')).toHaveValue('user-test')
 await expect(page.getByRole('button',{name:'授权并信任客户端审批'})).toBeVisible()
})
test('QR only polls on explicit click and hides QR on success',async({page})=>{
 let calls=0
 await page.route('**/login/qr/poll',async route=>{calls++;expect(route.request().headers()['x-csrf-token']).toBe('test-csrf');await route.fulfill({json:{status:'success'}})})
 await page.goto('/login/qr')
 await expect(page.getByRole('img',{name:'抖音登录二维码'})).toBeVisible()
 expect(calls).toBe(0)
 await page.getByRole('button',{name:'已扫码，开始检测'}).click()
 await expect(page.getByRole('status')).toContainText('登录成功')
 await expect(page.getByRole('img',{name:'抖音登录二维码'})).toHaveCount(0)
})
test('chunk upload resumes from server offset',async({page})=>{
 let offset=0,failed=false
 await page.route('**/upload/test/init',route=>route.fulfill({json:{uploaded_bytes:0}}))
 await page.route('**/upload/test/chunk',async route=>{
  expect(Number(route.request().headers()['upload-offset'])).toBe(offset)
  if(!failed){failed=true;offset=4;await route.fulfill({status:503,json:{error:'simulated disconnect'}});return}
  offset=8;await route.fulfill({json:{uploaded_bytes:offset}})
 })
 await page.route('**/upload/test/status',route=>route.fulfill({json:{uploaded_bytes:offset,complete:offset===8,upload_id:'fixture-id'}}))
 await page.goto('/upload/test')
 await page.locator('input[type=file]').setInputFiles({name:'test.mp4',mimeType:'video/mp4',buffer:Buffer.from('12345678')})
 await page.getByRole('button',{name:'安全上传'}).click()
 await expect(page.getByText('Upload ID: fixture-id')).toBeVisible()
})
