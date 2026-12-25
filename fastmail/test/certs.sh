#!/bin/sh
# Makes a throwaway certificate for the stand-in sites, and the policies that trust it.
# certs.sh <folder> <the image's policies.json>
set -eu
cd "$1"
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -keyout ca-key.pem -out ca.pem -subj "/CN=S71 test, not for use" -addext "basicConstraints=critical,CA:TRUE" 2>/dev/null
openssl req -newkey rsa:2048 -nodes -keyout key.pem -out req.pem -subj "/CN=stand-in" 2>/dev/null
printf 'subjectAltName=DNS:*.fastmail.com,DNS:*.fastmailusercontent.com,DNS:*.example.com,DNS:*.example.org\nextendedKeyUsage=serverAuth\n' > ext
openssl x509 -req -in req.pem -CA ca.pem -CAkey ca-key.pem -CAcreateserial -days 2 -extfile ext -out cert.pem 2>/dev/null
python3 -c 'import json, sys
p = json.load(open(sys.argv[1]))
p["policies"]["Certificates"] = {"Install": ["/test/ca.pem"]}
json.dump(p, open("policies.json", "w"))' "$2"
chmod a+r ./*
