package main

// The nginx text for a site behind the gateway (gateway.go).
//
// It all goes at the server level, which is where Nginx Proxy Manager puts a host's Advanced tab:
// above its own "location /" and any custom locations, and those inherit auth_request and
// error_page from there. (NPM drops its own "location /" when the Advanced text has one, so this
// must not.) Every location here sets its own headers, so nothing is inherited from NPM's
// WebSocket or proxy settings.

import "strings"

// gateNPM is what to paste into Nginx Proxy Manager's Advanced tab. It's also the part of a plain
// nginx server block that does the work.
func gateNPM(s GateSite, hub string) string { return gateBlock(s, hub, true) }

func gateBlock(s GateSite, hub string, npm bool) string {
	const end = "# end of the RaidPilot gateway\n"
	text := gateText
	if s.Kind == gateUnraid {
		text = strings.TrimSuffix(text, end) + "\n" + unraidNginx(s, npm) + end
	}
	return strings.NewReplacer("{label}", s.Label, "{host}", s.Host, "{hub}", hub, "{key}", s.ID+"."+s.Key, "{headers}", gateHeaders).Replace(
		strings.ReplaceAll(text, "{headers}", gateHeaders))
}

// gateHeaders is what the hub gets to see. The visitor's own headers aren't passed on, so nobody
// can slip one past nginx.
const gateHeaders = `    auth_request off;
    proxy_cache off;
    proxy_intercept_errors off;
    proxy_redirect off;
    proxy_connect_timeout 5s;
    proxy_read_timeout 15s;
    proxy_pass_request_body off;
    proxy_pass_request_headers off;
    proxy_set_header Content-Length "";
    proxy_set_header X-S71-Gate-Key "{key}";
    proxy_set_header X-S71-Gate-Uri $request_uri;
    proxy_set_header X-S71-Gate-Method $request_method;
    proxy_set_header X-S71-Gate-Rewrite "$http_x_original_url$http_x_rewrite_url$http_x_original_uri$http_x_forwarded_uri";
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header CF-IPCountry $http_cf_ipcountry;
    proxy_set_header Cookie $http_cookie;
    proxy_set_header User-Agent $http_user_agent;
    proxy_set_header Accept $http_accept;
    proxy_set_header Sec-Fetch-Mode $http_sec_fetch_mode;
    proxy_set_header Sec-Fetch-Dest $http_sec_fetch_dest;`

const gateText = `# RaidPilot gateway for {label} ({host}). Keep it to yourself: it holds this site's key.
auth_request /.s71-gate/check;
auth_request_set $s71_gate_answer $upstream_status;
error_page 401 = @s71_gate_signin;
error_page 500 = @s71_gate_closed;

# nginx asks the hub about every request
location = /.s71-gate/check {
    internal;
    client_max_body_size 0; # the size limit is up to the site; its default would refuse uploads here
{headers}
    proxy_pass {hub}/gate/n/check;
}

# signed out: to the hub's sign-in page (apps and scripts get a plain 401)
location @s71_gate_signin {
{headers}
    proxy_method GET;
    rewrite ^ /gate/n/signin? break;
    proxy_pass {hub};
}

# back from signing in: the hub sets this site's cookie
location = /.s71-gate/cb {
{headers}
    proxy_pass {hub}/gate/n/cb;
}

# no answer from the hub: stay closed
location @s71_gate_closed {
    auth_request off;
    default_type text/plain;
    add_header Cache-Control no-store always;
    return 503 "{host} is closed: RaidPilot, which checks who may open it, isn't answering or is locked. At home, use the site's own address on your network instead. (The check answered: $s71_gate_answer)\n";
}
# end of the RaidPilot gateway
`

// gateServer is a whole server block for a plain nginx.
func gateServer(s GateSite, hub string) string {
	name, port := hostOnly(s.Host), "443"
	if _, p, ok := strings.Cut(s.Host, ":"); ok {
		port = p
	}
	text := "    " + strings.ReplaceAll(strings.TrimSpace(gateBlock(s, hub, false)), "\n", "\n    ")
	text = strings.ReplaceAll(text, "\n    \n", "\n\n")
	site := "http://192.168.1.10:80;   # change to the site's own address"
	if s.Kind == gateUnraid {
		site = s.Direct + ";   # Unraid's address at home"
	}
	return strings.NewReplacer("{name}", name, "{port}", port, "{text}", text, "{site}", site).Replace(`server {
    listen {port} ssl;
    server_name {name};
    ssl_certificate     /etc/nginx/certs/{name}.crt;   # your certificate
    ssl_certificate_key /etc/nginx/certs/{name}.key;

{text}

    # the site itself
    location / {
        proxy_pass {site}
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $http_connection;
    }
}
`)
}
