import json, os, pathlib, subprocess, sys, tempfile, unittest, threading, http.server
from test_migration import Fixture
PW='fixture-admin-passphrase'

class AdminReviewTest(unittest.TestCase):
    def setUp(self):
        self.tmp=tempfile.TemporaryDirectory(dir='/tmp'); self.base=pathlib.Path(self.tmp.name)
        self.dest=self.base/'dest'; self.state=self.base/'admin'; self.dest.mkdir(mode=0o700); self.state.mkdir(mode=0o700)
        self.s=http.server.ThreadingHTTPServer(('127.0.0.1',0),Fixture)
        self.s.files={'chosen/a.txt':b'alpha','chosen/sub/b.txt':b'beta'}
        self.s.traversal=False; self.s.external=False; self.s.interrupt=None; self.s.change_during_get=False
        self.t=threading.Thread(target=self.s.serve_forever,daemon=True); self.t.start()
        self.url='http://127.0.0.1:'+str(self.s.server_port)
        r=self.run_cli('init-admin',pw=PW+'\n'); self.assertEqual(r.returncode,0,r.stderr)
    def tearDown(self): self.s.shutdown(); self.s.server_close(); self.t.join(); self.tmp.cleanup()
    def run_cli(self,mode,pw=None,extra=(),quota=10000,user='alice'):
        cmd=[sys.executable,'review_migration.py',mode,'--fixture','--admin-state',str(self.state)]
        if mode!='init-admin':
            cmd+=['--source',self.url,'--user',user,'--scope','chosen','--destination',str(self.dest),'--limit-bytes','10000','--quota-bytes',str(quota),'--reserve-bytes','1024']
        # CLI prompts via stdin in synthetic fixture only.
        if pw is None: pw=(PW+'\n' if mode=='review' else '')+'fixture\n'
        return subprocess.run(cmd+list(extra),input=pw,text=True,capture_output=True,timeout=25,env={**os.environ,'PYTHONDONTWRITEBYTECODE':'1'})
    def conflict(self,content=b'other'):
        d=self.dest/'alice'; d.mkdir(mode=0o700,exist_ok=True)
        p=d/'a.txt'; p.write_bytes(content); p.chmod(0o600); return p
    def preview(self,quota=10000):
        r=self.run_cli('preview',quota=quota); self.assertEqual(r.returncode,0,r.stderr); return json.loads(r.stdout.splitlines()[0])
    def review(self,plan,choice,pw=None,suffix=None,quota=10000):
        c=plan['conflicts'][0]
        extra=['--confirm',plan['preview_token'],'--conflict-id',c['id'],'--decision',choice]
        if suffix is not None: extra+=['--accept-suffix',suffix]
        return self.run_cli('review',pw,extra,quota)
    def copy(self,plan,quota=10000):
        return self.run_cli('copy',extra=['--confirm',plan['preview_token']],quota=quota)
    def test_identical_skip_and_no_review(self):
        p=self.conflict(b'alpha'); plan=self.preview(); self.assertEqual(plan['conflicts'],[])
        self.assertEqual(plan['identical'],1); r=self.copy(plan); self.assertEqual(r.returncode,0,r.stderr)
        self.assertEqual(p.read_bytes(),b'alpha')
    def test_admin_keep_both_explicit(self):
        p=self.conflict(b'longer and different'); plan=self.preview(); c=plan['conflicts'][0]
        self.assertNotIn('a.txt',json.dumps(plan)); self.assertNotEqual(self.copy(plan).returncode,0)
        self.assertNotEqual(self.review(plan,'keep-both').returncode,0)
        r=self.review(plan,'keep-both',suffix=c['suggested_suffix']); self.assertEqual(r.returncode,0,r.stderr)
        self.assertEqual(p.read_bytes(),b'longer and different'); self.assertEqual(len(list(p.parent.iterdir())),1)
        r=self.copy(plan); self.assertEqual(r.returncode,0,r.stderr)
        alt=p.parent/('a'+c['suggested_suffix']+'.txt')
        self.assertEqual(alt.read_bytes(),b'alpha'); self.assertEqual(p.read_bytes(),b'longer and different')
        self.assertEqual(self.copy(plan).returncode,0)
        raw=(self.state/'decisions.jsonl').read_text()
        self.assertNotIn('a.txt',raw); self.assertNotIn(PW,raw); self.assertNotIn('fixture_app_password',raw)
    def test_admin_skip_and_defer(self):
        p=self.conflict(); plan=self.preview()
        r=self.review(plan,'defer'); self.assertEqual(r.returncode,0,r.stderr)
        self.assertIn('conflict defer',self.copy(plan).stdout); self.assertEqual(p.read_bytes(),b'other')
        r=self.review(plan,'skip'); self.assertEqual(r.returncode,0,r.stderr)
        self.assertIn('conflict skip',self.copy(plan).stdout); self.assertEqual(p.read_bytes(),b'other')
    def test_wrong_admin_secret(self):
        self.conflict(); plan=self.preview()
        r=self.review(plan,'skip',pw='not-authorized\nfixture\n')
        self.assertIn('admin authentication required',r.stderr); self.assertFalse((self.state/'decisions.jsonl').exists())
    def test_source_and_destination_changed(self):
        p=self.conflict(); plan=self.preview()
        self.assertEqual(self.review(plan,'skip').returncode,0)
        p.write_bytes(b'changed destination'); self.assertIn('stale',self.copy(plan).stderr)
        plan2=self.preview(); self.assertEqual(plan2['conflicts'][0]['decision'],'pending')
        self.s.files['chosen/a.txt']=b'new source'; self.assertIn('stale',self.review(plan2,'skip').stderr)
    def test_quota_not_overridable(self):
        self.conflict(); plan=self.preview(quota=10)
        r=self.review(plan,'keep-both',suffix=plan['conflicts'][0]['suggested_suffix'],quota=10)
        self.assertIn('quota',r.stderr); self.assertFalse((self.state/'decisions.jsonl').exists())
    def test_path_failure_not_reviewable(self):
        self.conflict(); self.s.traversal=True; r=self.run_cli('preview')
        self.assertIn('unsafe',r.stderr); self.assertNotIn('preview_token',r.stdout)
    def test_tenant_failure_not_reviewable(self):
        self.conflict(); r=self.run_cli('preview',user='bob')
        self.assertNotEqual(r.returncode,0); self.assertNotIn('conflicts',r.stdout)
    def test_unsafe_symlink_not_reviewable(self):
        p=self.conflict(); p.unlink(); p.symlink_to('/dev/null')
        r=self.run_cli('preview'); self.assertNotEqual(r.returncode,0); self.assertNotIn('conflicts',r.stdout)
    def test_tampered_decision_and_forbidden_replace(self):
        self.conflict(); plan=self.preview()
        r=self.review(plan,'replace'); self.assertNotEqual(r.returncode,0)
        self.assertEqual(self.review(plan,'skip').returncode,0)
        f=self.state/'decisions.jsonl'; f.write_text(f.read_text().replace('"choice":"skip"','"choice":"defer"'))
        self.assertIn('invalid or reordered',self.copy(plan).stderr)
    def test_auth_failure_nonoverride(self):
        self.conflict(); plan=self.preview()
        r=self.review(plan,'skip',pw=PW+'\nwrong\n'); self.assertIn('HTTP 401',r.stderr)
        self.assertFalse((self.state/'decisions.jsonl').exists())
if __name__=='__main__': unittest.main(verbosity=2)
