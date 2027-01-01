"""Invented data only. The worker never accepts a source URL from the client."""
import hashlib, http.server, urllib.parse, xml.etree.ElementTree as ET
D='{DAV:}'; N='{http://nextcloud.org/ns}'; O='{http://owncloud.org/ns}'
BASE='/remote.php/dav/files/alice/'
class Fixture(http.server.BaseHTTPRequestHandler):
    def log_message(self,*args): pass
    def auth(self):
        if self.headers.get('Authorization')!='Basic YWxpY2U6Zml4dHVyZQ==':
            self.send_error(401); return False
        return True
    def do_PROPFIND(self):
        if not self.auth(): return
        self.rfile.read(int(self.headers.get('Content-Length','0')))
        path=urllib.parse.unquote(self.path[len(BASE):]).rstrip('/')
        files=self.server.files; folders={'','chosen','chosen/private','chosen/group'}
        if path not in folders and path not in files: self.send_error(404); return
        depth=int(self.headers['Depth'])
        entries=[path]+sorted(p for p in folders|files.keys() if depth==1 and p.rsplit('/',1)[0]==path and p!=path)
        root=ET.Element(D+'multistatus')
        for p in entries:
            row=ET.SubElement(root,D+'response'); ET.SubElement(row,D+'href').text=BASE+urllib.parse.quote(p,safe='/')+('/' if p in folders else '')
            ps=ET.SubElement(row,D+'propstat'); ET.SubElement(ps,D+'status').text='HTTP/1.1 200 OK'
            props=ET.SubElement(ps,D+'prop'); rt=ET.SubElement(props,D+'resourcetype')
            if p in folders: ET.SubElement(rt,D+'collection')
            else:
                ET.SubElement(props,D+'getcontentlength').text=str(len(files[p]))
                ET.SubElement(props,D+'getetag').text='"'+hashlib.sha256(files[p]).hexdigest()+'"'
                ET.SubElement(props,D+'getlastmodified').text='Wed, 20 Jul 2022 05:12:23 GMT'
            mount='shared' if p.endswith('/shared.txt') else 'group' if p=='chosen/group' else ''
            ET.SubElement(props,N+'mount-type').text=mount; ET.SubElement(props,N+'is-encrypted').text='0'
            ET.SubElement(props,O+'owner-id').text='bob' if mount=='shared' else 'alice'
            ET.SubElement(props,O+'permissions').text='G' if mount else 'RG'
        b=ET.tostring(root); self.send_response(207); self.send_header('Content-Length',str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_GET(self):
        if not self.auth(): return
        p=urllib.parse.unquote(self.path[len(BASE):]); self.server.gets.append(p)
        if p not in self.server.files: self.send_error(404); return
        b=self.server.files[p]; et='"'+hashlib.sha256(b).hexdigest()+'"'
        if self.headers.get('If-Match')!=et: self.send_error(412); return
        self.send_response(200); self.send_header('Content-Length',str(len(b))); self.send_header('ETag',et); self.end_headers(); self.wfile.write(b)
