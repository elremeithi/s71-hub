"""Exercise the real login page offline. Intercept every request before navigation."""
import os
from pathlib import Path
from playwright.sync_api import sync_playwright
web=Path(__file__).resolve().parents[1]/'hub/web'
with sync_playwright() as pw:
    b=pw.chromium.launch(executable_path=os.environ.get('TEST_BROWSER'))
    for width,enabled,native in [(360,True,False),(1280,True,False),(360,False,False),(360,True,True)]:
        page=b.new_page(viewport={'width':width,'height':800},user_agent='Fixture S71HubApp/3.20' if native else 'Fixture browser',service_workers='block')
        page.set_default_timeout(4000)
        requests=[]
        def handle(route):
            req=route.request
            path=req.url.split('/',3)[-1].split('?')[0]
            if path in ('login','assets/login.js','assets/hub.css'):
                return route.fulfill(path=web/('login.html' if path=='login' else path))
            if path=='api/config':
                return route.fulfill(json={'authentik':enabled,'totp':True,'ways':['password'],'version':'fixture'})
            if path=='auth/authentik/start':
                requests.append((req.method,req.headers.get('origin'),req.post_data))
                return route.fulfill(body='Synthetic provider only')
            return route.abort()
        page.route('**/*',handle)
        page.goto('https://hub.s71nas.com/login?authentik=failed')
        page.locator('input[name=code]').wait_for()
        page.locator('input[name=password]').wait_for()
        button=page.get_by_text('Continue with Authentik',exact=True)
        if enabled and not native:
            button.wait_for()
            page.get_by_role('alert').wait_for()
            page.locator('input[name=password]').fill('synthetic-unused')
            button.click()
            assert requests==[('POST','https://hub.s71nas.com',None)],requests
        else:
            assert not button.count()
        page.close()
        print('PASS',width,enabled,native)
    b.close()
