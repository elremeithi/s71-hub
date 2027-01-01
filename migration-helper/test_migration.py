import contextlib, hashlib, http.server, json, os, pathlib, subprocess, sys, tempfile, threading, unittest, urllib.parse, xml.etree.ElementTree as ET
from unittest.mock import patch
from migration import Dav, LocalFixture, Refuse

D='{DAV:}'; N='{http://nextcloud.org/ns}'; O='{http://owncloud.org/ns}'
BASE='/remote.php/dav/files/alice/'
class Fixture(http.server.BaseHTTPRequestHandler):
    def log_message(self,*a): pass
    def auth(self):
        if self.headers.get('Authorization')!='Basic YWxpY2U6Zml4dHVyZQ==':
            self.send_error(401); return False
        return True
    def do_PROPFIND(self):
        if not self.auth(): return
        self.rfile.read(int(self.headers.get('Content-Length','0')))
        path=urllib.parse.unquote(self.path[len(BASE):]).rstrip('/')
        files=self.server.files
        folders={'','chosen','chosen/sub','chosen/empty'}|getattr(self.server,'extra_folders',set())
        if hasattr(self.server,'requests'): self.server.requests.append(('PROPFIND',path,self.headers['Depth']))
        if path not in folders and path not in files: self.send_error(404); return
        depth=int(self.headers['Depth'])
        entries=[path]+sorted(p for p in folders|files.keys() if depth==1 and p.rsplit('/',1)[0]==path and p!=path)
        root=ET.Element(D+'multistatus')
        for p in entries:
            row=ET.SubElement(root,D+'response'); href=ET.SubElement(row,D+'href')
            href.text=BASE+urllib.parse.quote(p,safe='/')+('/' if p in folders else '')
            if self.server.traversal and p.endswith('a.txt'): href.text=BASE+'chosen/%2e%2e/escape'
            propstat=ET.SubElement(row,D+'propstat'); ET.SubElement(propstat,D+'status').text='HTTP/1.1 200 OK'
            props=ET.SubElement(propstat,D+'prop')
            rt=ET.SubElement(props,D+'resourcetype')
            if p in folders: ET.SubElement(rt,D+'collection')
            else:
                ET.SubElement(props,D+'getcontentlength').text=str(len(files[p]))
                ET.SubElement(props,D+'getetag').text='"'+hashlib.sha256(files[p]).hexdigest()+'"'
                ET.SubElement(props,D+'getlastmodified').text='Wed, 20 Jul 2022 05:12:23 GMT'
            meta={N+'mount-type':'external' if self.server.external and p.endswith('a.txt') else '', N+'is-encrypted':'0', O+'owner-id':'alice', O+'permissions':'RG'}
            meta.update(getattr(self.server,'meta',{}).get(p,{}))
            for name,value in meta.items():
                if value is not None: ET.SubElement(props,name).text=value
        b=ET.tostring(root); self.send_response(207); self.send_header('Content-Length',str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_GET(self):
        if not self.auth(): return
        p=urllib.parse.unquote(self.path[len(BASE):]);
        if hasattr(self.server,'requests'): self.server.requests.append(('GET',p,None))
        b=self.server.files[p]; et='"'+hashlib.sha256(b).hexdigest()+'"'
        if self.headers.get('If-Match')!=et: self.send_error(412); return
        if self.server.interrupt==p: self.send_error(503); return
        self.send_response(200); self.send_header('Content-Length',str(len(b))); self.send_header('ETag',et); self.end_headers(); self.wfile.write(b)
        if self.server.change_during_get: self.server.files[p]=b"new-"+b
class Test(unittest.TestCase):
    def setUp(self):
        self.tmp=tempfile.TemporaryDirectory(dir='/tmp'); self.root=pathlib.Path(self.tmp.name)
        self.s=http.server.ThreadingHTTPServer(('127.0.0.1',0),Fixture)
        self.s.files={'chosen/a.txt':b'alpha','chosen/sub/b.txt':b'beta'}
        self.s.traversal=False; self.s.external=False; self.s.interrupt=None; self.s.change_during_get=False
        self.t=threading.Thread(target=self.s.serve_forever,daemon=True); self.t.start()
        self.url='http://127.0.0.1:'+str(self.s.server_port)
    def tearDown(self): self.s.shutdown(); self.s.server_close(); self.t.join(); self.tmp.cleanup()
    def cli(self,mode='preview',token=None,quota=10000,reserve=1024,pw='fixture',extra=()):
        argv=[sys.executable,'migration.py',mode,'--source',self.url,'--user','alice','--scope','chosen','--destination',str(self.root),'--limit-bytes','10000','--quota-bytes',str(quota),'--reserve-bytes',str(reserve),'--fixture',*extra]
        if token: argv+=['--confirm',token]
        return subprocess.run(argv,input=pw+'\n',text=True,capture_output=True,timeout=20,env={**os.environ,'PYTHONDONTWRITEBYTECODE':'1'})
    def preview(self):
        r=self.cli(); self.assertEqual(r.returncode,0,r.stderr); return json.loads(r.stdout.splitlines()[0])['preview_token']
    def test_preview_copy_and_resume(self):
        token=self.preview(); self.assertEqual(list(self.root.iterdir()),[])
        r=self.cli('copy',token); self.assertEqual(r.returncode,0,r.stderr)
        self.assertEqual((self.root/'alice/a.txt').read_bytes(),b'alpha'); self.assertTrue((self.root/'alice/empty').is_dir())
        self.assertEqual((self.root/'alice/sub/b.txt').read_bytes(),b'beta')
        r=self.cli('copy',token); self.assertEqual(r.returncode,0,r.stderr); self.assertIn('already verified',r.stdout)
    def test_wrong_confirmation(self):
        self.assertNotEqual(self.cli('copy','bad').returncode,0); self.assertEqual(list(self.root.iterdir()),[])
    def test_auth(self):
        self.assertIn('HTTP 401',self.cli(pw='wrong').stderr); self.assertEqual(list(self.root.iterdir()),[])
    def test_quota_and_reserve(self):
        self.assertIn('quota',self.cli(quota=1).stderr); self.assertIn('reserve',self.cli(reserve=10**18).stderr)
    def test_traversal(self):
        self.s.traversal=True; self.assertIn('unsafe',self.cli().stderr); self.assertEqual(list(self.root.iterdir()),[])
    def test_external(self):
        self.s.external=True; r=self.cli(); self.assertEqual(r.returncode,0,r.stderr); self.assertEqual(json.loads(r.stdout.splitlines()[0])['excluded_roots'],{'nonlocal-mount':1})
    def test_changed(self):
        t=self.preview(); self.s.files['chosen/a.txt']=b'other'; r=self.cli('copy',t); self.assertIn('changed',r.stderr); self.assertEqual(list(self.root.iterdir()),[])
    def test_interruption(self):
        t=self.preview(); self.s.interrupt='chosen/sub/b.txt'; self.assertNotEqual(self.cli('copy',t).returncode,0)
        self.assertTrue((self.root/'alice/a.txt').exists()); self.assertFalse((self.root/'alice/sub/b.txt').exists())
        self.assertFalse(list(self.root.rglob('migration-part-*'))); self.s.interrupt=None
        self.assertEqual(self.cli('copy',t).returncode,0)
    def test_collision(self):
        t=self.preview(); (self.root/'alice').mkdir(mode=0o700)
        p=self.root/'alice/a.txt'; p.write_bytes(b'other'); p.chmod(0o600)
        r=self.cli('copy',t); self.assertIn('content collision',r.stderr); self.assertEqual(p.read_bytes(),b'other')
    def test_symlink(self):
        t=self.preview(); (self.root/'alice').mkdir(mode=0o700); (self.root/'alice/a.txt').symlink_to('/dev/null')
        self.assertNotEqual(self.cli('copy',t).returncode,0)
    def test_checksum(self):
        s=Dav(self.url,'alice','fixture',True); dest=LocalFixture(str(self.root),'alice',10000,1024)
        try:
            entry=s.inventory(10000,('chosen',))[0]
            with patch('migration.digest',return_value='bad'):
                with self.assertRaisesRegex(Refuse,'readback mismatch'): dest.copy(s,entry,('chosen',))
            self.assertFalse((self.root/'alice/a.txt').exists())
        finally: dest.close()
    def test_source_changes_after_read(self):
        t=self.preview(); self.s.change_during_get=True
        r=self.cli('copy',t); self.assertIn('changed',r.stderr)
        self.assertFalse((self.root/'alice/a.txt').exists())
    def test_atomic_collision_race(self):
        s=Dav(self.url,'alice','fixture',True); dest=LocalFixture(str(self.root),'alice',10000,1024)
        try:
            entry=s.inventory(10000,('chosen',))[0]; real_link=os.link
            def race(src,dst,**kwargs):
                victim=self.root/'alice/a.txt'; victim.write_bytes(b'other'); victim.chmod(0o600)
                return real_link(src,dst,**kwargs)
            with patch('migration.os.link',side_effect=race):
                with self.assertRaises(FileExistsError): dest.copy(s,entry,('chosen',))
            self.assertEqual((self.root/'alice/a.txt').read_bytes(),b'other')
        finally: dest.close()
    def test_no_live(self):
        argv=[sys.executable,'migration.py','preview','--source','https://invalid.example','--user','alice','--scope','chosen','--destination',str(self.root),'--limit-bytes','100','--quota-bytes','100','--reserve-bytes','1']
        r=subprocess.run(argv,capture_output=True,text=True,timeout=5)
        self.assertIn('synthetic-fixture only',r.stderr)
if __name__=='__main__': unittest.main(verbosity=2)
