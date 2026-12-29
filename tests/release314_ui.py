from playwright.sync_api import sync_playwright
from pathlib import Path
import os,time,json
root=Path(__file__).parent
assets=root.parent/'hub/web/assets'
js=(assets/'hub.js').read_text()
now=int(time.time()*1000)
def serve(r):
 p=r.request.url.split('fixture.test')[-1]
 if p=='/':return r.fulfill(content_type='text/html',body='<meta name="viewport" content="width=device-width,initial-scale=1"><div class="shell"><main class="content" id="main"><div id="test" class="page"></div></main></div>')
 if p=='/api/logs/s61':return r.fulfill(json={'connected':False,'events':[dict(priority=i,at=now,category='Storage',message='Drive failure reported' if i==2 else 'token=secret /private/scan.jpg') for i in range(2,7)]})
 if p.startswith('/api/logs?'):return r.fulfill(json={'entries':[],'sources':[]})
 if p=='/api/notices?critical=1':return r.fulfill(json=dict(coverage=dict(login=True),notices=[dict(at=now,level='ALERT',critical='login',severity=1,id='a'*16,text='private name')]))
 r.abort()
with sync_playwright() as p:
 b=p.chromium.launch(executable_path=os.getenv('TEST_BROWSER'))
 for w in [1200,360]:
  page=b.new_page(viewport={'width':w,'height':840},has_touch=w==360,is_mobile=w==360,permissions=['clipboard-read','clipboard-write'])
  page.set_default_timeout(3000);page.route('**/*',serve);page.goto('https://fixture.test/')
  if w==360:page.evaluate('document.documentElement.classList.add("in-app")')
  page.add_style_tag(path=assets/'hub.css')
  for f in ['critical.js','s61.js']:page.add_script_tag(path=assets/f)
  page.add_script_tag(content=js[:js.index('window.hubApi = api;')]+ 'const every=()=>{};'+js[js.index('const logName ='):js.index('// ---------------------------------------------------------------- one-time codes')])
  page.evaluate("pageLogs(document.querySelector('#test'),{},'')")
  page.get_by_role('tab',name='S61').click()
  page.get_by_text('S61 disconnected',exact=False).wait_for()
  assert page.locator('#s61Logs article').count()==3
  assert 'token' not in page.locator('#s61Logs').inner_text()
  assert page.locator('#s61Logs').evaluate('e=>e.scrollWidth<=e.clientWidth+1')
  page.locator('#s61Logs').screenshot(path=Path(os.getenv('TEST_OUTPUT','.'))/f'rc314-s61-{w}.png')
  assert page.locator('#s61Logs article strong').all_text_contents()==['Critical','Error','Warning']
  page.get_by_label('Minimum severity').select_option('2')
  page.get_by_label('Search S61').fill('drive')
  page.get_by_role('button',name='Copy Storage Critical').click()
  txt=page.evaluate('navigator.clipboard.readText()')
  assert 'Drive failure' in txt and 'secret' not in txt
  page.evaluate('() => {window.finishCheck=criticalPanel(document.querySelector("#main"));}')
  page.get_by_text('Critical · Repeated',exact=False).wait_for()
  page.get_by_text('Mute 1 hour').click()
  page.get_by_text('Acknowledge',exact=True).click()
  page.locator('summary').first.click()
  page.get_by_text('Test alert',exact=True).click()
  page.get_by_text('TEST · No incident',exact=False).wait_for()
  assert 'private name' not in page.locator('[role=alert]').inner_text()
  page.evaluate('window.finishCheck()')
  page.evaluate("pageLogs(document.querySelector('#test'),{},'s61')")
  page.get_by_text('S61 disconnected',exact=False).wait_for()
  assert page.locator('#s61Logs article').count()==3
  print('PASS',w)
  page.close()
 b.close()
