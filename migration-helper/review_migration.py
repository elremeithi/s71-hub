#!/usr/bin/env python3
"""Fixture-only migration and scoped admin conflict decisions; no destructive replacement."""
import argparse, datetime, getpass, hashlib, hmac, json, os, re, secrets, stat, sys
from migration import Dav, LocalFixture, Refuse, need, split_path, seg, digest, key

def canon(v): return json.dumps(v,sort_keys=True,separators=(',',':')).encode()
def sha(v): return hashlib.sha256(canon(v)).hexdigest()
def verify_pass(password,salt): return hashlib.pbkdf2_hmac('sha256',password.encode(),bytes.fromhex(salt),600000).hex()

class Admin:
    """Local fixture credential and signed audit ledger; not a production identity provider."""
    def __init__(self,root,create=False,fixture_secret=None):
        root=os.path.abspath(root)
        need(root.startswith(('/tmp/','/dev/shm/')) and os.path.realpath(root)==root,'admin state must use separate private tmpfs directory')
        self.fd=os.open(root,os.O_DIRECTORY|os.O_NOFOLLOW|os.O_RDONLY)
        self.root=root
        st=os.fstat(self.fd)
        need(st.st_uid==os.getuid() and stat.S_IMODE(st.st_mode)==0o700,'admin directory must be owner-only')
        mounts=[]
        with open('/proc/self/mountinfo') as f:
            for line in f:
                pre,post=line.split(' - ',1); mp=pre.split()[4].replace('\\040',' ')
                if root==mp or root.startswith(mp.rstrip('/')+'/'): mounts.append((len(mp),post.split()[0]))
        need(mounts and max(mounts)[1]=='tmpfs','admin state must be local tmpfs')
        if create:
            need(not os.listdir(self.fd),'admin state already initialized or not empty')
            pw=fixture_secret if fixture_secret is not None else getpass.getpass('Create fixture admin passphrase (local only): ')
            need(len(pw)>=12,'fixture admin passphrase requires 12 characters')
            salt=secrets.token_hex(16)
            data={'salt':salt,'pass':verify_pass(pw,salt),'key':secrets.token_hex(32)}
            f=os.open('admin.json',os.O_WRONLY|os.O_CREAT|os.O_EXCL|os.O_NOFOLLOW,0o600,dir_fd=self.fd)
            with os.fdopen(f,'wb') as out: out.write(canon(data)); out.flush(); os.fsync(out.fileno())
            os.fsync(self.fd); self.data=data
        else: self.data=json.loads(self.read('admin.json',4096))
    def close(self): os.close(self.fd)
    def open(self,name,flags=0):
        f=os.open(name,flags|os.O_NOFOLLOW,dir_fd=self.fd)
        s=os.fstat(f)
        if not(stat.S_ISREG(s.st_mode) and s.st_uid==os.getuid() and s.st_nlink==1 and stat.S_IMODE(s.st_mode)==0o600):
            os.close(f); raise Refuse('unsafe admin state file')
        return f
    def read(self,name,limit):
        with os.fdopen(self.open(name),'rb') as f: b=f.read(limit+1)
        need(len(b)<=limit,'admin audit ledger limit exceeded'); return b
    def check(self):
        pw=getpass.getpass('Fixture admin passphrase: ')
        need(hmac.compare_digest(verify_pass(pw,self.data['salt']),self.data['pass']),'admin authentication required')
    def mac(self,event): return hmac.new(bytes.fromhex(self.data['key']),canon(event),hashlib.sha256).hexdigest()
    def records(self):
        try: b=self.read('decisions.jsonl',4*1024*1024)
        except FileNotFoundError: return []
        events=[]; prev=''
        for line in b.splitlines():
            packet=json.loads(line); event=packet['event']; tag=packet['mac']
            need(hmac.compare_digest(self.mac(event),tag) and event['prev']==prev,'invalid or reordered admin ledger')
            prev=tag; events.append(packet)
        return events
    def decide(self,job,conflict,choice,suffix):
        events=self.records()
        event={'actor':'fixture-admin','job':job,'conflict':conflict,'choice':choice,'suffix':suffix,
               'at':datetime.datetime.now(datetime.timezone.utc).isoformat(),
               'prev':events[-1]['mac'] if events else ''}
        packet={'event':event,'mac':self.mac(event)}
        # Exclusive advisory lock across record check/append protects concurrent fixture reviewers.
        import fcntl
        try: f=self.open('decisions.jsonl',os.O_WRONLY|os.O_APPEND)
        except FileNotFoundError:
            f=os.open('decisions.jsonl',os.O_WRONLY|os.O_APPEND|os.O_CREAT|os.O_EXCL|os.O_NOFOLLOW,0o600,dir_fd=self.fd)
        with os.fdopen(f,'ab') as out:
            fcntl.flock(out.fileno(),fcntl.LOCK_EX)
            now=self.records()
            need(now==events,'admin ledger changed; retry review')
            out.write(canon(packet)+b'\n'); out.flush(); os.fsync(out.fileno())
        os.fsync(self.fd)
    def decision(self,job,conflict):
        matches=[p['event'] for p in self.records() if p['event']['job']==job and p['event']['conflict']==conflict]
        return matches[-1] if matches else None

def snapshot(target,entry):
    p=split_path(entry['path'])
    try:
        with target.folder(p[:-1]) as fd:
            st=os.stat(p[-1],dir_fd=fd,follow_symlinks=False)
            if entry['dir']:
                need(stat.S_ISDIR(st.st_mode) and st.st_uid==os.getuid() and stat.S_IMODE(st.st_mode)==0o700,'directory/type conflict cannot be admin-overridden')
                return {'kind':'dir'}
            need(stat.S_ISREG(st.st_mode) and st.st_uid==os.getuid() and st.st_nlink==1 and stat.S_IMODE(st.st_mode)==0o600 and st.st_dev==os.fstat(target.fd).st_dev,'unsafe destination item cannot be admin-overridden')
            f=os.open(p[-1],os.O_NOFOLLOW|os.O_RDONLY,dir_fd=fd)
            with os.fdopen(f,'rb') as inp:
                before=os.fstat(inp.fileno()); value=digest(inp); after=os.fstat(inp.fileno())
            def fingerprint(s): return (s.st_dev,s.st_ino,s.st_size,s.st_mtime_ns,s.st_ctime_ns)
            need(fingerprint(st)==fingerprint(before)==fingerprint(after),'destination changed while checking')
            return {'kind':'file','size':before.st_size,'sha256':value,'version':fingerprint(before)}
    except FileNotFoundError: return None
    except OSError: raise Refuse('unsafe destination path cannot be admin-overridden') from None

def conflict_id(job,entry,source_hash,snap): return sha([job,entry,source_hash,snap])
def rename(entry,cid):
    p=split_path(entry['path']); stem,ext=os.path.splitext(p[-1])
    suffix=' (import-'+cid[:12]+')'
    name=seg(stem+suffix+ext)
    return {**entry,'path':key(p[:-1]+(name,))},suffix

def assess(source,target,rows,scope,job):
    groups=set()
    for r in rows:
        k=r['path'].casefold(); need(k not in groups,'case-insensitive destination collision cannot be admin-overridden'); groups.add(k)
    result=[]; taken=set(groups)
    for r in rows:
        snap=snapshot(target,r)
        if r['dir'] or snap is None:
            result.append({'entry':r,'snap':snap,'status':'new' if snap is None else 'identical'}); continue
        source_hash=source.fetch(r,scope,None)
        if snap['sha256']==source_hash and snap['size']==r['size']:
            result.append({'entry':r,'snap':snap,'status':'identical','source_hash':source_hash}); continue
        cid=conflict_id(job,r,source_hash,snap)
        # All proposed alternate names are explicit, deterministic and isolated to the same folder.
        # Existing alternates are accepted only if already identical (safe restart).
        suggestion=None; suffix=None; alt_snap=None
        try:
            alt,suffix=rename(r,cid); n=alt['path'].casefold()
            if n not in taken:
                alt_snap=snapshot(target,alt)
                if alt_snap is None or (alt_snap['kind']=='file' and alt_snap['size']==r['size'] and alt_snap['sha256']==source_hash):
                    suggestion=alt; taken.add(n)
        except Refuse:
            # Unsafe destination traversal is never overridden; no keep-both suggestion.
            suggestion=None; suffix=None
        result.append({'entry':r,'snap':snap,'status':'conflict','source_hash':source_hash,'id':cid,'suggestion':suggestion,'suffix':suffix if suggestion else None,'alt_snap':alt_snap})
    return result

class AlternateSource:
    def __init__(self,source,item,target,scope):
        self.source=source; self.item=item; self.target=target; self.scope=scope
    def fetch(self,_,__,sink):
        # Bind the approved conflict's original target and source just before publishing.
        i=self.item
        need(snapshot(self.target,i['entry'])==i['snap'],'destination conflict changed; re-preview required')
        actual=self.source.fetch(i['entry'],self.scope,sink)
        need(actual==i['source_hash'],'source checksum changed; re-preview required')
        need(snapshot(self.target,i['entry'])==i['snap'],'destination conflict changed; re-preview required')
        return actual

def main():
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('mode',choices=['init-admin','preview','review','copy'])
    ap.add_argument('--source'); ap.add_argument('--user'); ap.add_argument('--scope'); ap.add_argument('--destination')
    ap.add_argument('--limit-bytes',type=int); ap.add_argument('--quota-bytes',type=int); ap.add_argument('--reserve-bytes',type=int)
    ap.add_argument('--fixture',action='store_true'); ap.add_argument('--admin-state',required=True)
    ap.add_argument('--confirm'); ap.add_argument('--conflict-id'); ap.add_argument('--decision',choices=['skip','keep-both','defer'])
    ap.add_argument('--accept-suffix')
    a=ap.parse_args(); d=None; admin=None; commit_lock=None
    try:
        need(a.fixture,'private build is synthetic-fixture only')
        if a.mode=='init-admin':
            admin=Admin(a.admin_state,True); print('Fixture admin created; no migration authorized.'); return 0
        need(all(v is not None for v in (a.source,a.user,a.scope,a.destination,a.limit_bytes,a.quota_bytes,a.reserve_bytes)),'explicit source, user, scope, destination and capacity limits required')
        need(a.scope and a.scope.strip('/')==a.scope and '//' not in a.scope,'explicit relative source folder required')
        need(min(a.limit_bytes,a.quota_bytes,a.reserve_bytes)>0,'positive capacity limits required')
        dst=os.path.abspath(a.destination); st=os.path.abspath(a.admin_state)
        need(os.path.commonpath([dst,st]) not in (dst,st),'admin state and destination must be isolated')
        admin=Admin(st)
        if a.mode=='review': admin.check()
        pw=getpass.getpass('Source fixture app password: ')
        source=Dav(a.source,a.user,pw,True); del pw
        scope=split_path(a.scope); d=LocalFixture(dst,a.user,a.quota_bytes,a.reserve_bytes)
        rows=source.inventory(a.limit_bytes,scope)
        job=sha({'source':source.base,'user':a.user,'scope':a.scope,'destination':d.root,'limits':[a.limit_bytes,a.quota_bytes,a.reserve_bytes],'rows':rows,'exclusion_fingerprint':source.exclusion_fingerprint})
        items=assess(source,d,rows,scope,job)
        missing=sum(i['entry']['size'] for i in items if i['status']=='new' and not i['entry']['dir'])
        decisions={}
        # Bound every decision to this exact job, source hash, existing destination version and suggestion.
        conflicts=[i for i in items if i['status']=='conflict']
        for i in conflicts:
            decision=admin.decision(job,i['id'])
            if decision:
                need(decision['choice'] in ('skip','defer','keep-both'),'invalid decision')
                if decision['choice']=='keep-both':
                    need(i['suggestion'] is not None and decision['suffix']==i['suffix'],'approved alternate no longer safe; re-preview')
                    if i['alt_snap'] is None: missing+=i['entry']['size']
                decisions[i['id']]=decision
        d.capacity(missing)
        # Only conflicts are version-bound: completed new files can be resumed safely with same token.
        token=sha([job,[{'id':i['id'],'suffix':i['suffix']} for i in conflicts]])
        # No source path, actual file name, credential, hash of contents or unrelated account in output.
        print(json.dumps({'mode':a.mode,'preview_token':token,'files':sum(not r['dir'] for r in rows),'new_bytes':missing,'excluded_roots':source.excluded,
            'identical':sum(i['status']=='identical' for i in items),'conflicts':[{'id':i['id'],'incoming_bytes':i['entry']['size'],'existing_bytes':i['snap']['size'],'suggested_suffix':i['suffix'],'decision':decisions.get(i['id'],{}).get('choice','pending')} for i in conflicts]}))
        if a.mode=='review':
            need(a.confirm==token,'stale or unconfirmed preview')
            i=next((i for i in conflicts if i['id']==a.conflict_id),None)
            need(i is not None and a.decision is not None,'unknown conflict or missing admin choice')
            need(snapshot(d,i['entry'])==i['snap'],'destination changed; re-preview')
            need(source.fetch(i['entry'],scope,None)==i['source_hash'],'source changed; re-preview')
            if a.decision=='keep-both':
                need(i['suggestion'] is not None and a.accept_suffix==i['suffix'],'exact safe suggested suffix confirmation required')
                need(snapshot(d,i['suggestion'])==i['alt_snap'],'alternate changed; re-preview')
                d.capacity(missing+(i['entry']['size'] if i['alt_snap'] is None and decisions.get(i['id'],{}).get('choice')!='keep-both' else 0))
            admin.decide(job,i['id'],a.decision,i['suffix'] if a.decision=='keep-both' else None)
            print('Admin decision recorded; no files changed.'); return 0
        if a.mode=='copy':
            need(a.confirm==token,'stale or unconfirmed preview')
            need(all(i['id'] in decisions for i in conflicts),'unresolved conflicts require admin review')
            if conflicts:
                # Prevent an authenticated reviewer changing choices during this fixture commit.
                import fcntl
                commit_lock=admin.open('decisions.jsonl')
                fcntl.flock(commit_lock,fcntl.LOCK_SH)
                need(all(admin.decision(job,i['id'])==decisions[i['id']] for i in conflicts),'admin decision changed; re-preview')
            deferred=0
            for i in items:
                r=i['entry']
                if i['status']=='conflict':
                    need(snapshot(d,r)==i['snap'],'destination conflict changed; re-preview')
                    need(source.fetch(r,scope,None)==i['source_hash'],'source changed; re-preview')
                    dec=decisions[i['id']]['choice']
                    if dec in ('skip','defer'):
                        deferred+=int(dec=='defer'); print('conflict '+dec,flush=True); continue
                    alt=i['suggestion']; need(snapshot(d,alt)==i['alt_snap'],'alternate changed; re-preview')
                    print(d.copy(AlternateSource(source,i,d,scope),alt,scope),flush=True)
                else:
                    # Revalidate identical data rather than just trusting assessment.
                    print(d.copy(source,r,scope),flush=True)
            print('Finished selected actions; source untouched. Deferred items remain unresolved.' if deferred else 'Finished selected actions; source untouched.')
            if deferred: return 3
        return 0
    except (Refuse,OSError,ValueError,UnicodeError,KeyError) as e:
        print('STOP: '+(str(e) if isinstance(e,Refuse) else 'filesystem, parsing or transport error'),file=sys.stderr); return 2
    finally:
        if commit_lock is not None: os.close(commit_lock)
        if d: d.close()
        if admin: admin.close()
if __name__=='__main__': sys.exit(main())
