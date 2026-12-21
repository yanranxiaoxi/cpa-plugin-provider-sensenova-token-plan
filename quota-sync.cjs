// Interactive helper. The browser owns sign-in; no cookie, password or token export.
const { chromium } = require('playwright');
const { setTimeout: delay } = require('node:timers/promises');
const plugin = 'provider-sensenova-token-plan';
const dashboard = 'https://platform.sensenova.cn/console';
const endpoint = 'https://platform.sensenova.cn/lite/console/v1/tokenplan/pool-usage';

function normalize(input) {
  const window = w => ({limit:w?.limit, remaining:w?.remaining, reset_at:w?.reset_at});
  return input.pools.filter(p => ['default','dedicated'].includes(p.pool_type)).map(p => ({
    pool_type:p.pool_type, window_5h:window(p.window_5h), window_7d:window(p.window_7d)
  }));
}

async function run() {
  const base = new URL(process.argv[2]);
  const id = process.argv[3];
  const admin = process.env.CPA_MANAGEMENT_KEY;
  delete process.env.CPA_MANAGEMENT_KEY;
  if (!admin || !/^sensenova-token-plan-[a-f0-9]{20}$/.test(id) || base.username || base.password || base.search || base.hash ||
      !(base.protocol === 'https:' || (base.protocol === 'http:' && ['127.0.0.1','localhost'].includes(base.hostname)))) {
    throw Error('invalid settings');
  }
  const api = async (path, body, extra={}) => {
    const res = await fetch(base.href.replace(/\/$/,'') + '/v8/management/' + path, {
      method:body?'POST':'GET', redirect:'error', signal:AbortSignal.timeout(15000),
      headers:{Authorization:`Bearer ${admin}`, 'Content-Type':'application/json', ...extra},
      body:body?JSON.stringify(body):undefined
    });
    if(!res.ok) throw Error(`CPA ${res.status}`);
    return res.json();
  };
  const files = (await api('credentials')).files;
  if(!files.some(x=>x.provider==='sensenova-token-plan' && [id,id+'.json'].includes(x.name))) throw Error('unknown credential');
  console.log('请在弹出的商汤官网中登录与该 API Key 对应的账号。关闭浏览器即可停止同步。');
  const browser = await chromium.launch({headless:false});
  try {
    const page = await browser.newPage({locale:'zh-CN',acceptDownloads:false});
    page.on('response', async res => {
      if(res.url().split('?')[0]!==endpoint || res.status()!==200) return;
      try {
        const pools = normalize(await res.json());
        const p = (await api('plugins')).plugins.find(x=>x.id===plugin && x.effective_enabled);
        if(!p) throw Error('not enabled');
        await api(`plugin-routes/${plugin}/sensenova/quota`, {id,pools}, {
          'X-CPA-Plugin-Generation':String(p.runtime_generation), 'X-CPA-Plugin-SHA256':p.artifact_sha256
        });
        console.log(new Date().toLocaleString(), '已同步积分池数量:', pools.length);
      } catch {console.error('同步失败，请检查账号、CPA 版本和网络。');}
    });
    await page.goto(dashboard,{waitUntil:'domcontentloaded',timeout:60000});
    const stop = new AbortController();
    page.once('close',()=>stop.abort());
    while(!page.isClosed()) {
      await delay(180000,null,{signal:stop.signal}).catch(()=>{});
      if(page.isClosed())break;
      const url = new URL(page.url());
      if(url.origin==='https://platform.sensenova.cn' && /^\/console\/?$/.test(url.pathname)) {
        await page.reload({waitUntil:'domcontentloaded',timeout:60000}).catch(()=>console.error('控制台刷新失败'));
      }
    }
  } finally { await browser.close(); }
}
module.exports={normalize};
if(require.main===module) run().catch(()=>{
  console.error('请检查 CPA_MANAGEMENT_KEY、可信的 CPA 地址、认证文件 ID 和 Playwright 浏览器。');
  process.exitCode=1;
});
