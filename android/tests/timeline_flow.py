"""Real hub Timeline renderer, Android asset and bundled Leaflet. Only synthetic in-memory responses."""
import os
from pathlib import Path
from playwright.sync_api import sync_playwright

root=Path(__file__).resolve().parents[2]
assets=root/'hub/web/assets'
hub=(assets/'hub.js').read_text()
render=hub[hub.index('const TL_OSM_CREDIT'):hub.index('\n}',hub.index('async function pageTimeline'))+2]
overlay=(root/'android/app/src/main/assets/timeline-page.js').read_text()
origin='https://fixture.invalid'
data=dict(origin=origin,access=True,on=True,scheduled=True,paused=False,days=31,hours='08:00-18:00',
          zone='Asia/Dubai',status='Waiting for scheduled hours',detail=0,action='s71hub:timeline-fixture-',
          description='Moving 3 min / 50 m · Still 10 min / 100 m. Prefers network location and passive fixes. GPS fallback without a network provider. May miss short stops or turns. No rapid map or place checks.')
fixture="""
const ago=()=>"just now", S={me:{}}, $=(q,e=document)=>e.querySelector(q), $$=(q,e=document)=>e.querySelectorAll(q);
const every=()=>{}, awayStrip=()=>'', awayWire=()=>{}, esc=String, loadLeaflet=async()=>{};
const mapFactory=L.map;
L.map=(...args)=>window.testMap=mapFactory(...args);
async function api(method,path) {
 if(method!=='GET') throw new Error('unexpected write');
 return {status:{lastUpload:1,lastDevice:"Test phone"},places:[],days:{},tileUrl:'https://fixture.invalid/tile/{z}/{x}/{y}',trips:[{start:36000000,end:37200000,distance:1700,mode:'walking',from:0,to:3}],
 path:[[0,0,36000000],[.003,.004,36500000],[.003,.008,36900000],[.009,.008,37200000]],rough:[],stops:[],stays:[],recorded:4,distance:1700};
}
"""
html="""<!doctype html><html class="in-app"><head><meta name="viewport" content="width=device-width, initial-scale=1"></head>
<body><div class="shell"><main id="main" class="content"><div class="page"></div></main></div></body></html>"""
tile="""<svg xmlns="http://www.w3.org/2000/svg" width="256" height="256">
<rect width="256" height="256" fill="#242f35"/><path stroke="#3b5056" stroke-width="9" fill="none" d="M0 40H256M0 120H256M0 208H256M50 0V256M190 0V256"/>
<text x="80" y="98" font-size="12" fill="#9eb5be">Test map</text></svg>"""

def layout(p):
    assert p.evaluate("""()=>{
      const page=document.querySelector('.page'), panel=document.querySelector('.rp-recording');
      if (page.scrollWidth>page.clientWidth+1 || panel.scrollHeight>panel.clientHeight+1 ||
          panel.getBoundingClientRect().bottom>document.querySelector('#tlMap').getBoundingClientRect().top) return false;
      return [...panel.querySelectorAll('button,input:not([type=checkbox]),label')].every(el=>{
        el.scrollIntoView({block:'center'});
        const r=el.getBoundingClientRect();
        return r.height>=47 && r.left>=0 && r.right<=innerWidth+1 && r.top>=-1 && r.bottom<=innerHeight+1 &&
          el.scrollWidth<=el.clientWidth+1 && el.scrollHeight<=el.clientHeight+1;
      });
    }"""
    ),p.evaluate("""()=>[...document.querySelectorAll('.page,.rp-recording,.rp-recording *')].filter(x=>x.scrollWidth>x.clientWidth+1).map(x=>[x.className,x.scrollWidth,x.clientWidth])""")

with sync_playwright() as pw:
    b=pw.chromium.launch(executable_path=os.environ['TEST_BROWSER'])
    for width,height,scale,density in [(320,568,1,2),(412,892,1,2.625),(360,800,1.5,3),(412,892,1.6,2.625)]:
        p=b.new_page(viewport=dict(width=width,height=height),is_mobile=True,has_touch=True,device_scale_factor=density)
        errors=[]
        p.on('pageerror',lambda e: errors.append(str(e)))
        p.set_default_timeout(3500)
        p.route('**/*',lambda r: r.fulfill(body=html,content_type='text/html') if r.request.is_navigation_request() else
                r.fulfill(body=tile,content_type='image/svg+xml') if '/tile/' in r.request.url else r.abort())
        p.goto(origin+'/#/timeline')
        p.add_style_tag(path=str(assets/'hub.css'))
        p.add_style_tag(path=str(assets/'leaflet/leaflet.css'))
        p.add_style_tag(content='html,body {font-size:'+str(scale*14)+'px}')
        p.add_script_tag(path=str(assets/'leaflet/leaflet.js'))
        p.add_script_tag(content=fixture+render)
        apply="d=>("+overlay+")(d)"
        # The real router sets the active page before the history request resolves.
        p.evaluate("""()=>{S.page={key:'timeline',el:document.querySelector('.page')};
            S.page.el.innerHTML='<div class="muted">Loading…</div>'}""")
        p.evaluate(apply,data)
        def frequencies(enabled):
            for name in ('Low','Medium','High','Off'):
                b=p.get_by_role('button',name='Tracking frequency '+name,exact=True)
                assert b.count()==1 and b.is_visible() and b.is_enabled()==enabled, name
        frequencies(True)
        p.evaluate("S.page.el.innerHTML='<div class=err>History unavailable</div>'")
        p.wait_for_selector('.rp-recording')
        frequencies(True)
        p.evaluate(apply,dict(data,access=False))
        frequencies(False)
        assert p.get_by_role('button',name='Set up Timeline on this phone').is_visible()
        assert 'Asia/Dubai' not in p.locator('.rp-recording').inner_text()
        p.evaluate(apply,data)
        p.evaluate("pageTimeline(document.querySelector('.page'),{timers:[]},'')")
        p.wait_for_selector('.rp-recording')
        p.wait_for_selector('#tlMap.leaflet-container')
        frequencies(True)
        p.evaluate("document.querySelector('h1').textContent='الجدول الزمني'")
        p.locator('.rp-recording').evaluate('el=>el.remove()')
        p.wait_for_selector('.rp-recording')
        frequencies(True)
        layout(p)
        p.get_by_role('button',name='Schedule',exact=True).tap()
        p.locator('#rp-hours').fill('21:00-06:00')
        p.evaluate(apply,data)
        assert p.locator('#rp-hours').input_value()=='21:00-06:00'
        layout(p)
        p.set_viewport_size(dict(width=height,height=width))
        layout(p)
        p.set_viewport_size(dict(width=width,height=height))
        assert p.locator('#rp-hours').input_value()=='21:00-06:00'
        layout(p)
        p.get_by_role('button',name='Cancel',exact=True).tap()
        if width==412 and scale==1:
            # Capture a single full-length scroll preview while retaining the actual phone map height.
            p.evaluate("document.querySelector('#tlMap').style.height=document.querySelector('#tlMap').offsetHeight+'px'")
            total=p.evaluate("document.querySelector('.page').scrollHeight")
            p.set_viewport_size(dict(width=width,height=total+10))
            p.wait_for_timeout(350)
            p.evaluate("document.querySelector('.page').scrollTop=0")
            p.screenshot(path=os.getenv('PREVIEW','/tmp/timeline-flow.png'),scale='css')
            p.set_viewport_size(dict(width=width,height=height))
        p.locator('#tlMap').evaluate("m=>m.scrollIntoView({block:'center'})")
        p.wait_for_timeout(300)
        def swipe():
            cd=p.context.new_cdp_session(p)
            for y in range(height//2-65,height//2+65,10):
                cd.send('Input.dispatchTouchEvent',dict(type='touchStart' if y==height//2-65 else 'touchMove',touchPoints=[dict(x=width//2,y=y)]))
                p.wait_for_timeout(20)
            cd.send('Input.dispatchTouchEvent',dict(type='touchEnd',touchPoints=[]))
            cd.detach()
            p.wait_for_timeout(400)
        scroll="document.querySelector('.page').scrollTop"
        before=p.evaluate(scroll)
        swipe()
        assert p.evaluate(scroll)<before, (before,p.evaluate(scroll))
        p.locator('.rp-pan').tap()
        p.locator('#tlMap').evaluate("m=>m.scrollIntoView({block:'center'})")
        center=p.evaluate('testMap.getCenter().lat')
        swipe()
        assert p.evaluate('testMap.getCenter().lat')!=center
        zoom=p.evaluate('testMap.getZoom()')
        p.locator('.leaflet-control-zoom-out').tap()
        p.wait_for_timeout(450)
        assert p.evaluate('testMap.getZoom()')<zoom
        # Pinch in the active map using two touchscreen contacts, then return to page scrolling.
        zoom=p.evaluate('testMap.getZoom()')
        cd=p.context.new_cdp_session(p)
        for radius in range(24,84,4):
            points=[dict(x=width//2+sign*radius,y=height//2,id=i) for i,sign in enumerate((-1,1))]
            cd.send('Input.dispatchTouchEvent',dict(type='touchStart' if radius==24 else 'touchMove',touchPoints=points))
            p.wait_for_timeout(25)
        cd.send('Input.dispatchTouchEvent',dict(type='touchEnd',touchPoints=[]))
        cd.detach()
        p.wait_for_timeout(500)
        assert p.evaluate('testMap.getZoom()')>zoom
        p.locator('.rp-pan').tap()
        p.locator('#tlDel').scroll_into_view_if_needed()
        assert p.locator('#tlDel').bounding_box()['y']<height
        p.locator('#tlPrev').tap()
        p.wait_for_selector('#tlMap.leaflet-container')
        assert p.locator('.rp-recording').count()==1
        assert p.locator('.rp-pan').count()==1
        p.evaluate(apply,dict(data,on=False,status='Off'))
        assert p.locator('[aria-label="Tracking frequency Off"]').get_attribute('aria-pressed')=='true'
        frequencies(True)
        p.evaluate("location.hash='#/home'")
        p.wait_for_selector('.rp-recording',state='detached')
        assert not errors, errors
        p.close()
        print('PASS',width,height,scale,density)
    b.close()
