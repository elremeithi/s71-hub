#!/usr/bin/env python3
"""Private same-container worker. Fixed synthetic input, no arbitrary endpoint or path."""
import json, os, pathlib, secrets, sys, tempfile, threading, http.server
sys.path.insert(0,str(pathlib.Path(__file__).resolve().parent))
from migration import Dav, LocalFixture, Refuse, need
from review_migration import Admin, assess, snapshot, sha, AlternateSource
from lab_fixture import Fixture

def result(value): print(json.dumps(value,separators=(',',':')),flush=True)
def run():
    # /dev/shm is Docker's private tmpfs. No actual /config or data-volume access.
    with tempfile.TemporaryDirectory(prefix='raidpilot-migration-',dir='/dev/shm') as tmp:
        base=pathlib.Path(tmp); dst=base/'staging'; state=base/'audit'; dst.mkdir(mode=0o700); state.mkdir(mode=0o700)
        owner=dst/'alice'; owner.mkdir(mode=0o700)
        for n,b in [('same.txt',b'unchanged'),('conflict.txt',b'existing')]:
            p=owner/n; p.write_bytes(b); p.chmod(0o600)
        server=http.server.ThreadingHTTPServer(('127.0.0.1',0),Fixture)
        server.files={'chosen/same.txt':b'unchanged','chosen/conflict.txt':b'incoming','chosen/private/new.txt':b'new','chosen/shared.txt':b'foreign','chosen/group/not-owned.txt':b'group'}
        server.gets=[]
        thread=threading.Thread(target=server.serve_forever,daemon=True); thread.start()
        source=Dav('http://127.0.0.1:'+str(server.server_port),'alice','fixture',True)
        admin=Admin(str(state),True,fixture_secret=secrets.token_hex(32))
        d=LocalFixture(str(dst),'alice',1024*1024,1024*1024); scope=('chosen',)
        try:
            def plan():
                rows=source.inventory(1024*1024,scope)
                job=sha({'source':source.base,'user':'alice','scope':'chosen','destination':d.root,'limits':[1024*1024]*3,'rows':rows,'exclusion_fingerprint':source.exclusion_fingerprint})
                items=assess(source,d,rows,scope,job); conflicts=[i for i in items if i['status']=='conflict']
                decisions={}; missing=sum(i['entry']['size'] for i in items if i['status']=='new' and not i['entry']['dir'])
                for i in conflicts:
                    dec=admin.decision(job,i['id'])
                    if dec:
                        need(dec['choice'] in ('skip','defer','keep-both'),'invalid decision')
                        if dec['choice']=='keep-both':
                            need(i['suggestion'] is not None and dec['suffix']==i['suffix'],'alternate changed; re-preview')
                            if i['alt_snap'] is None: missing+=i['entry']['size']
                        decisions[i['id']]=dec
                d.capacity(missing)
                token=sha([job,[{'id':i['id'],'suffix':i['suffix']} for i in conflicts]])
                view={'preview_token':token,'files':sum(not r['dir'] for r in rows),'new_bytes':missing,'identical':sum(i['status']=='identical' for i in items),'excluded_roots':source.excluded,
                    'conflicts':[{'id':i['id'],'incoming_bytes':i['entry']['size'],'existing_bytes':i['snap']['size'],'suggested_suffix':i['suffix'],'decision':decisions.get(i['id'],{}).get('choice','pending')} for i in conflicts]}
                return job,items,conflicts,decisions,missing,view
            def foreign_safe():
                need(all(p in ('chosen/same.txt','chosen/conflict.txt','chosen/private/new.txt') for p in server.gets),'excluded source access detected')
            for line in sys.stdin:
                try:
                    need(len(line)<=8192,'request too large'); q=json.loads(line)
                    need(type(q) is dict and set(q)<= {'action','confirm','id','decision','suffix'},'invalid request')
                    action=q.get('action'); job,items,conflicts,decisions,missing,view=plan()
                    if action=='preview': foreign_safe(); result({'ok':True,'view':view}); continue
                    need(q.get('confirm')==view['preview_token'],'preview changed or missing')
                    if action=='review':
                        i=next((i for i in conflicts if i['id']==q.get('id')),None); decision=q.get('decision')
                        need(i is not None and decision in ('skip','defer','keep-both'),'unknown conflict or choice')
                        need(snapshot(d,i['entry'])==i['snap'] and source.fetch(i['entry'],scope,None)==i['source_hash'],'conflict changed')
                        if decision=='keep-both':
                            need(i['suggestion'] is not None and q.get('suffix')==i['suffix'],'accept exact proposed suffix')
                            need(snapshot(d,i['suggestion'])==i['alt_snap'],'alternate changed')
                            d.capacity(missing+(i['entry']['size'] if i['alt_snap'] is None and decisions.get(i['id'],{}).get('choice')!='keep-both' else 0))
                        admin.decide(job,i['id'],decision,i['suffix'] if decision=='keep-both' else None)
                        foreign_safe(); result({'ok':True,'view':plan()[-1]}); continue
                    need(action=='verify','invalid action')
                    need(all(i['id'] in decisions for i in conflicts),'unresolved conflicts need review')
                    deferred=0; copied=0; identical=0
                    for i in items:
                        r=i['entry']
                        if i['status']=='conflict':
                            need(snapshot(d,r)==i['snap'] and source.fetch(r,scope,None)==i['source_hash'],'conflict changed')
                            decision=decisions[i['id']]['choice']
                            if decision!='keep-both': deferred+=int(decision=='defer'); continue
                            alt=i['suggestion']; need(snapshot(d,alt)==i['alt_snap'],'alternate changed')
                            out=d.copy(AlternateSource(source,i,d,scope),alt,scope)
                        else: out=d.copy(source,r,scope)
                        copied+=int(out=='copied and verified'); identical+=int(out=='already verified')
                    foreign_safe(); need((owner/'conflict.txt').read_bytes()==b'existing','original modified')
                    result({'ok':True,'verified':True,'copied':copied,'identical':identical,'deferred':deferred,'view':plan()[-1]})
                except (Refuse,OSError,ValueError,KeyError,TypeError):
                    # Do not emit stack traces, paths, source names or credentials.
                    result({'ok':False})
        finally:
            d.close(); admin.close(); server.shutdown(); server.server_close(); thread.join()
if __name__=='__main__': run()
