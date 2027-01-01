import json, os, pathlib, subprocess, tempfile, threading, unittest, http.server, sys
from migration import Dav, Refuse
from test_migration import Fixture, N, O
from test_review_migration import PW

class OwnershipTest(unittest.TestCase):
    def setUp(self):
        self.tmp=tempfile.TemporaryDirectory(dir='/tmp'); base=pathlib.Path(self.tmp.name)
        self.dest=base/'dest'; self.admin=base/'admin'; self.dest.mkdir(mode=0o700); self.admin.mkdir(mode=0o700)
        self.s=http.server.ThreadingHTTPServer(('127.0.0.1',0),Fixture)
        self.s.files={
            'chosen/a.txt':b'alpha','chosen/sub/b.txt':b'beta',
            'chosen/bob-share.txt':b'alpha','chosen/unknown-owner.txt':b'no',
            'chosen/blank-owner.txt':b'no','chosen/missing-mount.txt':b'no',
            'chosen/foreign-owner.txt':b'other','chosen/unknown-mount.txt':b'no',
            'chosen/group/secret.txt':b'group','chosen/external/remote.txt':b'external',
            'chosen/bob-folder/secret.txt':b'bob',
            'chosen/missing-permissions.txt':b'no'}
        self.s.extra_folders={'chosen/group','chosen/external','chosen/bob-folder'}
        self.s.meta={
            'chosen/bob-share.txt':{N+'mount-type':'shared',O+'owner-id':'bob',O+'permissions':'G'},
            'chosen/bob-folder':{N+'mount-type':'shared',O+'owner-id':'bob',O+'permissions':'G'},
            'chosen/group':{N+'mount-type':'group'},
            'chosen/external':{N+'mount-type':'external'},
            'chosen/unknown-owner.txt':{O+'owner-id':None},
            'chosen/blank-owner.txt':{O+'owner-id':''},
            'chosen/missing-mount.txt':{N+'mount-type':None},
            'chosen/foreign-owner.txt':{O+'owner-id':'bob'},
            'chosen/unknown-mount.txt':{N+'mount-type':'custom'},
            'chosen/missing-permissions.txt':{O+'permissions':None},
        }
        self.s.requests=[]; self.s.traversal=False; self.s.external=False; self.s.interrupt=None; self.s.change_during_get=False
        self.t=threading.Thread(target=self.s.serve_forever,daemon=True); self.t.start()
        self.url='http://127.0.0.1:'+str(self.s.server_port)
    def tearDown(self): self.s.shutdown(); self.s.server_close(); self.t.join(); self.tmp.cleanup()
    def cli(self,mode,extra=(),review=False,scope='chosen',pw=None):
        prefix=[sys.executable,'review_migration.py' if review else 'migration.py',mode,'--fixture']
        if review: prefix+=['--admin-state',str(self.admin)]
        if mode!='init-admin':
            prefix+=['--source',self.url,'--user','alice','--scope',scope,'--destination',str(self.dest),'--limit-bytes','10000','--quota-bytes','10000','--reserve-bytes','1024']
        return subprocess.run(prefix+list(extra),input=pw or ('fixture\n' if mode!='review' else PW+'\nfixture\n'),text=True,capture_output=True,timeout=30,env={**os.environ,'PYTHONDONTWRITEBYTECODE':'1'})
    def plan(self,review=False):
        r=self.cli('preview',review=review); self.assertEqual(r.returncode,0,r.stderr)
        return json.loads(r.stdout.splitlines()[0])
    def assert_no_foreign_reads(self):
        g=[p for m,p,_ in self.s.requests if m=='GET']
        self.assertTrue(set(g)<= {'chosen/a.txt','chosen/sub/b.txt'},g)
        descend=[p for m,p,d in self.s.requests if m=='PROPFIND' and d=='1']
        self.assertTrue(set(descend)<= {'chosen','chosen/sub','chosen/empty'},descend)
    def test_mixed_inventory_and_copy(self):
        plan=self.plan()
        self.assertEqual(plan['excluded_roots'],{'nonlocal-mount':4,'unverified-owner':2,'unverified-mount':2,'other-owner':1,'shared-or-unverified-access':1})
        self.assertEqual(plan['files'],2); self.assertEqual(plan['source_bytes'],9)
        self.assertFalse(any(m=='GET' for m,_,_ in self.s.requests))
        r=self.cli('copy',['--confirm',plan['preview_token']]); self.assertEqual(r.returncode,0,r.stderr)
        self.assertEqual((self.dest/'alice/a.txt').read_bytes(),b'alpha')
        self.assertEqual((self.dest/'alice/sub/b.txt').read_bytes(),b'beta')
        self.assertFalse((self.dest/'alice/bob-share.txt').exists())
        self.assertFalse((self.dest/'alice/group').exists()); self.assert_no_foreign_reads()
        self.assertNotIn('bob-share.txt',r.stdout)
    def test_explicit_mount_scope_blocked_before_listing(self):
        r=self.cli('preview',scope='chosen/group'); self.assertIn('ownership/mount',r.stderr)
        self.assertFalse(any(m=='PROPFIND' and p=='chosen/group' and d=='1' for m,p,d in self.s.requests))
        self.assert_no_foreign_reads()
    def test_ancestor_changed_before_get(self):
        d=Dav(self.url,'alice','fixture',True); rows=d.inventory(10000,('chosen',)); entry=next(r for r in rows if r['path']=='sub/b.txt')
        self.s.meta['chosen/sub']={N+'mount-type':'shared',O+'owner-id':'bob'}
        self.s.requests.clear()
        with self.assertRaisesRegex(Refuse,'ownership/mount'): d.fetch(entry,('chosen',),None)
        self.assertFalse(any(m=='GET' for m,_,_ in self.s.requests))
    def test_owner_revocation_before_get(self):
        d=Dav(self.url,'alice','fixture',True); row=next(r for r in d.inventory(10000,('chosen',)) if r['path']=='a.txt')
        self.s.meta['chosen/a.txt']={O+'owner-id':''}; self.s.requests.clear()
        with self.assertRaisesRegex(Refuse,'ownership or mount changed'): d.fetch(row,('chosen',),None)
        self.assertFalse(any(m=='GET' for m,_,_ in self.s.requests))
    def test_admin_cannot_review_excluded_data_or_cross_owner_dedup(self):
        r=self.cli('init-admin',review=True,pw=PW+'\n'); self.assertEqual(r.returncode,0,r.stderr)
        (self.dest/'alice').mkdir(mode=0o700)
        same=self.dest/'alice/a.txt'; same.write_bytes(b'alpha'); same.chmod(0o600)
        plan=self.plan(review=True)
        self.assertEqual(plan['identical'],1); self.assertEqual(plan['conflicts'],[])
        r=self.cli('review',['--confirm',plan['preview_token'],'--conflict-id','excluded-bob','--decision','skip'],review=True)
        self.assertIn('unknown conflict',r.stderr); self.assertFalse((self.admin/'decisions.jsonl').exists())
        r=self.cli('copy',['--confirm',plan['preview_token']],review=True); self.assertEqual(r.returncode,0,r.stderr)
        self.assert_no_foreign_reads(); self.assertFalse((self.dest/'alice/bob-share.txt').exists())
    def test_unknown_selected_scope_fail_closed(self):
        self.s.meta['chosen']={O+'owner-id':None}
        r=self.cli('preview'); self.assertIn('ownership/mount',r.stderr)
        self.assertFalse(any(m=='GET' or (m=='PROPFIND' and d=='1') for m,_,d in self.s.requests))
    def test_adapter_never_allows_write_method(self):
        d=Dav(self.url,'alice','fixture',True)
        with self.assertRaisesRegex(Refuse,'read-only'): d.req('DELETE',('chosen','a.txt'))
        self.assertEqual(self.s.requests,[])
    def test_excluded_change_invalidates_old_preview(self):
        plan=self.plan(); self.s.meta['chosen/bob-share.txt']={N+'mount-type':'',O+'owner-id':'alice',O+'permissions':'G'}
        r=self.cli('copy',['--confirm',plan['preview_token']]); self.assertIn('changed',r.stderr)
        self.assertFalse(any(m=='GET' for m,_,_ in self.s.requests)); self.assertEqual(list(self.dest.iterdir()),[])
if __name__=='__main__': unittest.main(verbosity=2)
