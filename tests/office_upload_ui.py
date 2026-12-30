"""Loopback browser test with real transfer, storage and editor host and a stub editor."""
import io, os, sys, zipfile
from pathlib import Path
from playwright.sync_api import sync_playwright
origin=sys.argv[1]
assert origin.startswith('http://127.0.0.1:')
assets=Path('web/assets')
source=(assets/'hub.js').read_text()
js=source[:source.index('// ---------------------------------------------------------------- state & routing')]
js+='const S={me:{office:{enabled:true}}};function showPage(k,render){return render(document.querySelector("main"),{})} function every(){}'
js+=source[source.index('function route()'):source.index('const currentKey =')]
js+=source[source.index('const OFFICE_ICON ='):source.index('// ---------------------------------------------------------------- podcasts')]
with sync_playwright() as pw:
    b=pw.chromium.launch(executable_path=os.environ['TEST_BROWSER'])
    for width in (1280,360):
        p=b.new_page(viewport=dict(width=width,height=800),has_touch=width==360)
        p.set_default_timeout(3000)
        p.route('**/*',lambda r:r.continue_() if r.request.url.startswith(origin+'/') else r.abort())
        p.on('pageerror',lambda err:print(err))
        def pick(name,data):
            with p.expect_file_chooser() as fc:
                button=p.locator('#ofUpload')
                button.tap() if width==360 else button.click()
            fc.value.set_files(dict(name=name,mimeType='application/octet-stream',buffer=data))
        for ext,part,kind,tag in [('docx','word/document','wordprocessingml.document','document'),('xlsx','xl/workbook','spreadsheetml.sheet','workbook'),('pptx','ppt/presentation','presentationml.presentation','presentation')]:
            p.goto(origin+'/#/office/Work')
            p.add_style_tag(path=assets/'hub.css')
            p.add_script_tag(url=origin+'/assets/transfer.js')
            p.add_script_tag(content=js)
            p.evaluate('route()')
            assert p.locator('[data-new]').count()==3
            pick('bad.'+ext,b'bad')
            p.wait_for_function('document.querySelector("#ofUploadStatus").textContent.length && !document.querySelector("#ofUpload").disabled')
            f=io.BytesIO()
            with zipfile.ZipFile(f,'w') as z:
                z.writestr('[Content_Types].xml',f'<Types><Override PartName="/{part}.xml" ContentType="application/vnd.openxmlformats-officedocument.{kind}.main+xml"/></Types>')
                z.writestr(part+'.xml',f'<{tag}/>')
            pick('fixture.'+ext,f.getvalue())
            p.wait_for_url('**/office/edit?**')
            expected='fixture'+(' (2)' if width==360 else '')+'.'+ext
            p.frame_locator('#oeFrame').get_by_text(expected+' '+str(len(f.getvalue())),exact=True).wait_for()
        p.close()
