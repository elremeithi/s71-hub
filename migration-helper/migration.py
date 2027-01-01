#!/usr/bin/env python3
"""Private fixture-first Nextcloud -> private per-person RaidPilot staging helper."""
import argparse, base64, contextlib, getpass, hashlib, json, os, pathlib, re, ssl, stat, sys, tempfile
import urllib.request as U
import urllib.parse as P
import urllib.error
import xml.etree.ElementTree as ET
from email.utils import parsedate_to_datetime

D='{DAV:}'; NC='{http://nextcloud.org/ns}'; OC='{http://owncloud.org/ns}'
MAX_XML=8*1024*1024; MAX_FILES=10000; MAX_DEPTH=40; BLOCK=1024*1024
BODY=b'''<?xml version="1.0"?><d:propfind xmlns:d="DAV:" xmlns:nc="http://nextcloud.org/ns" xmlns:oc="http://owncloud.org/ns"><d:prop><d:resourcetype/><d:getcontentlength/><d:getetag/><d:getlastmodified/><nc:mount-type/><nc:is-encrypted/><oc:owner-id/><oc:permissions/></d:prop></d:propfind>'''
class Refuse(Exception): pass
def need(ok, msg):
    if not ok: raise Refuse(msg)
def seg(s):
    need(isinstance(s,str) and 0<len(s.encode('utf-8'))<=240 and s not in ('.','..') and not s.startswith('.') and not any(c in s for c in '/\\:\x00') and not any(ord(c)<32 or ord(c)==127 for c in s) and not s.endswith((' ',' .','.')), 'unsafe or hidden path component')
    return s
def split_path(s):
    return tuple(seg(x) for x in s.split('/') if x) if s else ()
def key(path): return '/'.join(path)
class NoRedirect(U.HTTPRedirectHandler):
    def redirect_request(self,*a,**k): raise Refuse('redirect refused; use exact trusted Nextcloud origin')
class Dav:
    def __init__(self,url,user,password,fixture):
        p=P.urlsplit(url); need(not p.username and not p.password and not p.query and not p.fragment and p.hostname and p.scheme in ('https','http'), 'invalid source URL')
        need(not p.path or all(x not in ('.','..') for x in p.path.split('/')), 'invalid source base')
        need(p.scheme=='https' or (fixture and p.hostname in ('127.0.0.1','::1')), 'HTTPS required outside loopback fixture')
        if fixture: need(p.hostname in ('127.0.0.1','::1'), 'fixture must be loopback')
        self.base=url.rstrip('/')+'/remote.php/dav/files/'+P.quote(seg(user),safe='')+'/'
        self.user=user; self.scope=P.urlsplit(self.base).path; self.excluded={}; self.exclusion_fingerprint=''
        self.origin=(p.scheme,p.netloc); self.auth='Basic '+base64.b64encode((user+':'+password).encode()).decode()
        self.client=U.build_opener(U.ProxyHandler({}),NoRedirect(),U.HTTPSHandler(context=ssl.create_default_context()))
    def url(self,path,folder=False):
        return self.base+'/'.join(P.quote(x,safe='') for x in path)+('/' if folder and path else '')
    def req(self,method,path,folder=False,headers=None,data=None):
        need(method in ('PROPFIND','GET'),'source adapter is read-only')
        h={'Authorization':self.auth,'Accept-Encoding':'identity','Cache-Control':'no-cache'}
        h.update(headers or {})
        try: return self.client.open(U.Request(self.url(path,folder),data=data,headers=h,method=method),timeout=25)
        except urllib.error.HTTPError as e:
            raise Refuse('source HTTP '+str(e.code)) from None
        except (OSError,urllib.error.URLError) as e: raise Refuse('source unavailable or TLS verification failed') from None
    def href(self,href):
        p=P.urlsplit(href)
        need(not p.query and not p.fragment and (not p.netloc or (p.scheme,p.netloc)==self.origin), 'foreign DAV href')
        need(p.path.startswith(self.scope), 'DAV href outside account')
        raw=p.path[len(self.scope):].rstrip('/')
        need(not re.search(r'%2f|%5c|%00',raw,re.I), 'encoded separator refused')
        return tuple(seg(P.unquote(x,errors='strict')) for x in raw.split('/')) if raw else ()
    def prop(self,path,depth,folder):
        with self.req('PROPFIND',path,folder,{'Depth':str(depth),'Content-Type':'application/xml'},BODY) as r:
            need(r.status==207,'PROPFIND did not return multistatus'); b=r.read(MAX_XML+1)
        need(len(b)<=MAX_XML and b'<!DOCTYPE' not in b.upper() and b'<!ENTITY' not in b.upper(),'invalid or oversized DAV XML')
        try: root=ET.fromstring(b)
        except ET.ParseError: raise Refuse('invalid DAV XML') from None
        need(root.tag==D+'multistatus','invalid DAV response')
        result={}
        for row in root.findall(D+'response'):
            href=row.findtext(D+'href'); need(href is not None,'missing DAV href'); rel=self.href(href)
            need(rel[:len(path)]==path and len(rel)<=len(path)+depth,'unrequested DAV item')
            need(rel not in result,'duplicate DAV item')
            props={}; ambiguous=set()
            for ps in row.findall(D+'propstat'):
                if re.fullmatch(r'HTTP/\d(?:\.\d)? 200(?: .*)?',ps.findtext(D+'status','')):
                    for x in ps.findall(D+'prop/*'):
                        if x.tag in props: ambiguous.add(x.tag)
                        props[x.tag]=x
            def val(k):
                if k not in props or k in ambiguous or len(props[k]): return None
                return props[k].text or ''
            mount=val(NC+'mount-type'); owner=val(OC+'owner-id')
            encrypted=val(NC+'is-encrypted'); perm=val(OC+'permissions')
            reason=None
            if mount is None: reason='unverified-mount'
            elif mount in ('shared','group','external','external-session'): reason='nonlocal-mount'
            elif mount!='': reason='unverified-mount'
            elif owner is None or owner=='': reason='unverified-owner'
            elif owner!=self.user: reason='other-owner'
            elif encrypted!='0': reason='encrypted-or-unverified'
            elif not perm or not re.fullmatch(r'[SRMGDNVWCK]+',perm) or 'G' not in perm or 'M' in perm or 'S' in perm: reason='shared-or-unverified-access'
            elif D+'resourcetype' not in props or D+'resourcetype' in ambiguous: reason='unverified-type'
            else:
                rt=props[D+'resourcetype']
                if any(x.tag!=D+'collection' for x in rt) or len(rt)>1: reason='unverified-type'
            if reason:
                result[rel]={'excluded':reason}; continue
            isdir=props[D+'resourcetype'].find(D+'collection') is not None
            a={'path':key(rel),'dir':isdir}
            if not isdir:
                size=val(D+'getcontentlength'); et=val(D+'getetag')
                need(size is not None and size.isdigit() and et and re.fullmatch(r'"[^"\r\n]{1,200}"',et),'missing size or strong ETag')
                a.update(size=int(size),etag=et,mtime=val(D+'getlastmodified'))
            result[rel]=a
        need(path in result,'DAV response omitted requested item')
        return result
    def verified_folder(self,path):
        a=self.prop(path,0,True)[path]
        need('excluded' not in a and a.get('dir') is True,'selected scope or ancestor ownership/mount cannot be verified')
    def ancestors(self,path):
        for n in range(len(path)+1): self.verified_folder(path[:n])
    def inventory(self,limit,source_scope):
        need(source_scope,'explicit selected source folder required')
        self.ancestors(source_scope)
        stack=[source_scope]; out=[]; seen=set(); total=0; excluded=[]
        while stack:
            p=stack.pop(); need(len(p)<=MAX_DEPTH,'directory depth exceeded')
            self.ancestors(p)
            rows=self.prop(p,1,True)
            need('excluded' not in rows[p] and rows[p].get('dir') is True,'source folder ownership changed')
            for rel,a in sorted(rows.items()):
                if rel==p: continue
                need(rel not in seen,'duplicate inventory item'); seen.add(rel)
                need(len(seen)<=MAX_FILES,'inventory item ceiling exceeded')
                if 'excluded' in a:
                    excluded.append((key(rel),a['excluded']))
                    continue  # never descend or GET the item; no destination conflict review.
                if a['dir']: stack.append(rel)
                else: total+=a['size']; need(total<=limit,'source byte ceiling exceeded')
                a['path']=key(rel[len(source_scope):]); out.append(a)
        self.excluded={}
        for _, reason in excluded: self.excluded[reason]=self.excluded.get(reason,0)+1
        self.exclusion_fingerprint=hashlib.sha256(json.dumps(sorted(excluded),separators=(',',':')).encode()).hexdigest()
        return sorted(out,key=lambda a:a['path'])
    def verify(self,entry,scope):
        p=scope+split_path(entry['path'])
        self.ancestors(p[:-1])
        current=self.prop(p,0,False)[p]
        need('excluded' not in current,'source ownership or mount changed; re-preview required')
        current['path']=entry['path']; need(current==entry,'source changed since preview')
    def fetch(self,entry,scope,sink):
        self.verify(entry,scope); p=scope+split_path(entry['path'])
        h=hashlib.sha256(); n=0
        with self.req('GET',p,headers={'If-Match':entry['etag']}) as r:
            need(r.status==200 and r.headers.get('ETag')==entry['etag'] and r.headers.get('Content-Encoding','identity')=='identity','source ETag changed or untrusted response')
            while b:=r.read(BLOCK):
                n+=len(b); need(n<=entry['size'],'source grew during copy'); h.update(b)
                if sink: sink.write(b)
        need(n==entry['size'],'source size mismatch'); self.verify(entry,scope)
        return h.hexdigest()
def digest(f):
    h=hashlib.sha256()
    while b:=f.read(BLOCK): h.update(b)
    return h.hexdigest()
class LocalFixture:
    """Only a temporary local POSIX root held with no-follow dirfds."""
    def __init__(self,root,user,quota,reserve):
        need(os.name=='posix' and sys.platform.startswith('linux'),'fixture local adapter requires Linux')
        self.root=os.path.abspath(root); need(self.root.startswith(('/tmp/','/dev/shm/')),'fixture staging must be under /tmp')
        need(os.path.realpath(self.root)==self.root,'symlink staging root refused')
        # Allow only tmpfs; never open a mapped share or arbitrary mounted filesystem.
        fd=os.open(self.root,os.O_DIRECTORY|os.O_NOFOLLOW|os.O_RDONLY)
        self.fd=fd
        try:
            need(os.stat(self.root).st_uid==os.getuid() and stat.S_IMODE(os.fstat(fd).st_mode)==0o700,'staging root must be owner-only mode 0700')
            fs=os.statvfs(self.root)
            # Check Linux mountinfo longest mountpoint (no browsing shared files).
            mounts=[]
            with open('/proc/self/mountinfo') as f:
                for line in f:
                    pre,post=line.split(' - ',1); mp=pre.split()[4].replace('\\040',' ')
                    if self.root==mp or self.root.startswith(mp.rstrip('/')+'/'): mounts.append((len(mp),post.split()[0]))
            need(mounts and max(mounts)[1]=='tmpfs','only local tmpfs fixture staging is permitted')
            need(os.listdir(fd)==[] or os.listdir(fd)==[seg(user)],'staging must contain only the selected user')
            self.user=seg(user); self.quota=quota; self.reserve=reserve
        except: os.close(fd); raise
    def close(self): os.close(self.fd)
    @contextlib.contextmanager
    def folder(self,parts,create=False):
        fd=os.dup(self.fd)
        try:
            for name in (self.user,)+parts:
                seg(name)
                if create:
                    try: os.mkdir(name,0o700,dir_fd=fd)
                    except FileExistsError: pass
                new=os.open(name,os.O_DIRECTORY|os.O_NOFOLLOW|os.O_RDONLY,dir_fd=fd); os.close(fd); fd=new
                need(os.fstat(fd).st_dev==os.fstat(self.fd).st_dev and os.fstat(fd).st_uid==os.getuid() and stat.S_IMODE(os.fstat(fd).st_mode)==0o700,'unsafe destination directory')
            yield fd
        finally: os.close(fd)
    def used(self):
        total=0
        def walk(fd,depth):
            nonlocal total
            need(depth<=MAX_DEPTH,'destination depth exceeded')
            for n in os.listdir(fd):
                seg(n); st=os.stat(n,dir_fd=fd,follow_symlinks=False)
                need(st.st_uid==os.getuid() and st.st_dev==os.fstat(self.fd).st_dev,'unsafe existing destination')
                if stat.S_ISDIR(st.st_mode):
                    f=os.open(n,os.O_DIRECTORY|os.O_NOFOLLOW,dir_fd=fd)
                    try: walk(f,depth+1)
                    finally: os.close(f)
                else:
                    need(stat.S_ISREG(st.st_mode) and st.st_nlink==1 and stat.S_IMODE(st.st_mode)==0o600,'unsupported existing destination')
                    total+=st.st_size
        try:
            with self.folder(()) as fd: walk(fd,0)
        except FileNotFoundError: pass
        return total
    def capacity(self,extra):
        f=os.fstatvfs(self.fd); need(f.f_frsize>0 and f.f_blocks>0,'unknown capacity')
        need(f.f_bavail*f.f_frsize>=extra+self.reserve,'insufficient free space/reserve')
        need(self.used()+extra<=self.quota,'destination quota ceiling exceeded')
    def existing(self,entry):
        p=split_path(entry['path'])
        try:
            with self.folder(p[:-1]) as fd:
                st=os.stat(p[-1],dir_fd=fd,follow_symlinks=False)
                if entry['dir']: need(stat.S_ISDIR(st.st_mode),'destination file/folder collision'); return True
                need(stat.S_ISREG(st.st_mode) and st.st_nlink==1 and st.st_uid==os.getuid() and st.st_size==entry['size'],'destination collision'); return True
        except FileNotFoundError: return False
        except OSError: raise Refuse('unsafe destination path or collision') from None
    def copy(self,source,entry,scope):
        p=split_path(entry['path'])
        if entry['dir']:
            source.ancestors(scope+p)
            with self.folder(p,True): pass
            return 'directory'
        self.capacity(0 if self.existing(entry) else entry['size'])
        with self.folder(p[:-1],True) as fd:
            if self.existing(entry):
                f=os.open(p[-1],os.O_NOFOLLOW|os.O_RDONLY,dir_fd=fd)
                with os.fdopen(f,'rb') as inp: local=digest(inp)
                need(local==source.fetch(entry,scope,None),'destination content collision')
                return 'already verified'
            # Private file same filesystem; hard-link publication cannot overwrite.
            tmp='migration-part-'+os.urandom(12).hex()
            f=os.open(tmp,os.O_CREAT|os.O_EXCL|os.O_NOFOLLOW|os.O_WRONLY,0o600,dir_fd=fd)
            try:
                with os.fdopen(f,'wb') as out:
                    expected=source.fetch(entry,scope,out); out.flush(); os.fsync(out.fileno())
                f=os.open(tmp,os.O_NOFOLLOW|os.O_RDONLY,dir_fd=fd)
                with os.fdopen(f,'rb') as inp: need(digest(inp)==expected,'destination SHA-256 readback mismatch')
                if entry.get('mtime'):
                    try: ts=parsedate_to_datetime(entry['mtime']).timestamp(); os.utime(tmp,(ts,ts),dir_fd=fd,follow_symlinks=False)
                    except (ValueError,TypeError,OverflowError): pass
                os.link(tmp,p[-1],src_dir_fd=fd,dst_dir_fd=fd,follow_symlinks=False); os.fsync(fd)
                return 'copied and verified'
            finally: os.unlink(tmp,dir_fd=fd)
def main():
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('mode',choices=['preview','copy']); ap.add_argument('--source',required=True); ap.add_argument('--user',required=True); ap.add_argument('--scope',required=True,help='one explicitly selected source folder; no full-account scan')
    ap.add_argument('--destination',required=True); ap.add_argument('--adapter',choices=['local-fixture'],default='local-fixture')
    ap.add_argument('--limit-bytes',type=int,required=True); ap.add_argument('--quota-bytes',type=int,required=True); ap.add_argument('--reserve-bytes',type=int,required=True)
    ap.add_argument('--fixture',action='store_true'); ap.add_argument('--confirm'); a=ap.parse_args()
    target=None
    try:
        need(a.fixture,'private build is synthetic-fixture only; live source/copy not enabled')
        need(a.scope and a.scope.strip('/')==a.scope and '//' not in a.scope,'explicit relative source folder required')
        need(min(a.limit_bytes,a.quota_bytes,a.reserve_bytes)>0,'positive limits and reserve required')
        scope=split_path(a.scope)
        password=getpass.getpass('Source app password (local, not stored): ')
        source=Dav(a.source,a.user,password,a.fixture); del password
        target=LocalFixture(a.destination,a.user,a.quota_bytes,a.reserve_bytes)
        rows=source.inventory(a.limit_bytes,scope)
        groups=set()
        for row in rows:
            k=row['path'].casefold(); need(k not in groups,'case-insensitive destination collision'); groups.add(k)
        missing=sum(r['size'] for r in rows if not r['dir'] and not target.existing(r))
        for r in rows:
            if r['dir']: target.existing(r)
        target.capacity(missing)
        plan={'source':source.base,'scope':a.scope,'user':a.user,'destination':target.root,'limits':[a.limit_bytes,a.quota_bytes,a.reserve_bytes],'rows':rows,'exclusion_fingerprint':source.exclusion_fingerprint}
        token=hashlib.sha256(json.dumps(plan,sort_keys=True,separators=(',',':')).encode()).hexdigest()
        print(json.dumps({'mode':a.mode,'files':sum(not r['dir'] for r in rows),'folders':sum(r['dir'] for r in rows),'source_bytes':sum(r.get('size',0) for r in rows),'new_bytes':missing,'excluded_roots':source.excluded,'preview_token':token}))
        if a.mode=='copy':
            need(a.confirm==token,'copy requires exact preview token; inventory has changed or commit not confirmed')
            for r in rows:
                # Never output file names, credentials or actual source metadata in logs.
                print(target.copy(source,r,scope),flush=True)
            print('Complete; source untouched.')
        return 0
    except (Refuse,OSError,ValueError,UnicodeError) as e:
        print('STOP: '+(str(e) if isinstance(e,Refuse) else 'filesystem, parsing or transport error'),file=sys.stderr); return 2
    finally:
        if target: target.close()
if __name__=='__main__': sys.exit(main())
