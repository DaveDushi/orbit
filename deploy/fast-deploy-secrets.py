#!/usr/bin/env python3
# Fails (exit 1) when a real secret value of this VM appears in the given text file (for example the outgoing git diff).
# Values: env values named *KEY*/*SECRET*/*TOKEN*/*PASSWORD*/*DSN*, the lines of files named by *_FILE vars, the
# Jean bridge secrets. Prints counts and names only, never values. Run as root (it reads /etc/orbit).
import glob, os, re, sys

values = {}

def add(name, value):
    value = value.strip().strip('"').strip("'")
    if len(value) >= 12:
        values[name] = value

for env_file in ['/etc/orbit/orbit.env', '/etc/orbit/agent.env']:
    for line in open(env_file):
        m = re.match(r'^([A-Z0-9_]+)=(.*)$', line.strip())
        if not m:
            continue
        key, value = m.groups()
        if key.endswith('_FILE') and os.path.isfile(value.strip()):
            data = open(value.strip(), errors='ignore').read()
            for i, l in enumerate(data.splitlines()):
                if len(l.strip()) >= 20 and not l.startswith('-----'):
                    add(f'{key}#line{i}', l)
        elif re.search(r'KEY|SECRET|TOKEN|PASSWORD|DSN', key) and not value.startswith('http') or re.search(r'://[^/@]+:[^/@]+@', value):
            add(key, value)
for f in glob.glob('/root/ops/jean-bridge/secrets/*'):
    if os.path.isfile(f):
        add(os.path.basename(f), open(f).read())

text = open(sys.argv[1], errors='ignore').read()
hits = sorted({k.split('#')[0] for k, v in values.items() if v in text})
print(f'{len(values)} secret values checked, {len(hits)} found' + (f': {", ".join(hits)}' if hits else ''))
sys.exit(1 if hits else 0)
