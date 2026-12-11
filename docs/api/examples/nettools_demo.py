#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Démonstration de bout en bout de l'API NetTools (bibliothèque standard uniquement).

Variables d'environnement :
  NETTOOLS_URL      URL de base (défaut http://127.0.0.1:8742)
  NETTOOLS_API_KEY  clé API (jamais affichée par ce script)

Options :
  --setup-lab   enregistre les commutateurs simulés de tools/simswitch (127.0.0.1-2:2222)
  --group NOM   groupe ciblé (défaut « Lab simulé »)
  --apply       exécute réellement le playbook après la simulation (sinon dry-run seul)

À utiliser avec des équipements simulés ou de test : sans --apply, rien n'est modifié.
"""
import argparse
import json
import os
import sys
import urllib.error
import urllib.request

BASE = os.environ.get("NETTOOLS_URL", "http://127.0.0.1:8742").rstrip("/")
KEY = os.environ.get("NETTOOLS_API_KEY", "")


def call(method, path, body=None, headers=None, expect=(200, 201, 202)):
    req = urllib.request.Request(BASE + path, method=method,
                                 data=None if body is None else json.dumps(body).encode())
    req.add_header("Authorization", "Bearer " + KEY)
    req.add_header("Content-Type", "application/json")
    for k, v in (headers or {}).items():
        req.add_header(k, v)
    try:
        with urllib.request.urlopen(req, timeout=120) as resp:
            status, raw = resp.status, resp.read()
    except urllib.error.HTTPError as err:
        status, raw = err.code, err.read()
    doc = json.loads(raw or b"{}")
    if status not in expect:
        e = doc.get("error", {})
        sys.exit(f"{method} {path} -> {status} {e.get('code')}: {e.get('message')}")
    return status, doc


def follow(job_id):
    """Lit le flux SSE du job jusqu'à sa fin et affiche la progression."""
    req = urllib.request.Request(f"{BASE}/api/v1/jobs/{job_id}/events")
    req.add_header("Authorization", "Bearer " + KEY)
    with urllib.request.urlopen(req, timeout=300) as resp:
        event = None
        for line in resp:
            line = line.decode().rstrip("\n")
            if line.startswith("event: "):
                event = line[7:]
            elif line.startswith("data: ") and event:
                data = json.loads(line[6:]).get("data") or {}
                print(f"    {event:<22} {json.dumps(data, ensure_ascii=False)[:100]}")
                if event in ("job:succeeded", "job:failed", "job:cancelled"):
                    return


def find(items, **kw):
    return next((i for i in items if all(i.get(k) == v for k, v in kw.items())), None)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--setup-lab", action="store_true")
    ap.add_argument("--group", default="Lab simulé")
    ap.add_argument("--apply", action="store_true")
    args = ap.parse_args()
    if not KEY:
        sys.exit("NETTOOLS_API_KEY n'est pas défini")

    print("1. Authentification")
    me = call("GET", "/api/v1/me")[1]["data"]
    print(f"    clé « {me['name']} », scopes : {', '.join(me['scopes'])}")

    if args.setup_lab:
        creds = call("GET", "/api/v1/credentials")[1]["data"]
        cred = find(creds, name="simswitch") or call("POST", "/api/v1/credentials", {
            "name": "simswitch", "username": "netops", "password": "Sim-Pass-1"})[1]["data"]
        groups = call("GET", "/api/v1/groups")[1]["data"]
        grp = find(groups, name=args.group) or call("POST", "/api/v1/groups", {"name": args.group})[1]["data"]
        for i in (1, 2):
            ip = f"127.0.0.{i}"
            if not call("GET", f"/api/v1/devices?ips={ip}")[1]["data"]:
                call("POST", "/api/v1/devices", {"ip": ip, "hostname": f"SIM-SW{i}", "vendor": "cisco",
                                                 "ssh_port": 2222, "credential_id": cred["id"],
                                                 "group_id": grp["id"]})

    print("2. Inventaire")
    _, devs = call("GET", "/api/v1/devices?limit=50")
    print(f"    {devs['meta']['pagination']['total']} équipement(s)")
    for d in devs["data"][:10]:
        print(f"    - {d['hostname'] or '?':<12} {d['ip']:<15} {d.get('vendor', '')}")

    print("3. Sélection du groupe")
    grp = find(call("GET", "/api/v1/groups")[1]["data"], name=args.group)
    if not grp:
        sys.exit(f"groupe {args.group!r} introuvable (utilisez --setup-lab)")
    print(f"    {grp['name']} ({grp['id']})")
    target = {"group_id": grp["id"]}

    print("4. Lancement d'une opération (commande en lecture seule)")
    job = call("POST", "/api/v1/commands/run", {**target, "commands": ["show version"]})[1]["data"]
    print(f"    job {job['id']} : {job['status']}")

    print("5. Suivi de la progression (SSE)")
    follow(job["id"])

    print("6. Résultats")
    job = call("GET", f"/api/v1/jobs/{job['id']}?wait_seconds=30")[1]["data"]
    for r in job.get("result") or []:
        print(f"    {r['ip']}: {r.get('error') or 'OK'} ({r['duration_ms']} ms)")

    print("7. Sauvegarde des configurations")
    job = call("POST", "/api/v1/backups/run?wait=120", target)[1]["data"]
    for b in job.get("result") or []:
        print(f"    {b['config_type']} {b['status']} {b['file_size_bytes']} octets (sauvegarde {b['id'][:8]})")

    print("8. Simulation d'une modification (dry-run)")
    pbs = call("GET", "/api/v1/playbooks")[1]["data"]
    pb = find(pbs, name="Demo NTP") or call("POST", "/api/v1/playbooks", {"name": "Demo NTP", "content": (
        "name: Demo NTP\nsteps:\n  - name: conf\n    command: configure terminal\n"
        "  - name: ntp\n    command: ntp server 192.0.2.123\n  - name: end\n    command: end\n")})[1]["data"]
    plan = call("POST", f"/api/v1/playbooks/{pb['id']}/run?dry_run=true", target)[1]["data"]
    print("    " + json.dumps(plan, ensure_ascii=False)[:300])

    print("9. Modification autorisée")
    # Sans confirmation : 428 + jeton à usage unique lié à cette opération et ces cibles.
    status, doc = call("POST", f"/api/v1/playbooks/{pb['id']}/run?wait=120", target, expect=(428,))
    token = (doc["error"].get("details") or {}).get("confirmation_token")
    print(f"    sans confirmation -> {status} {doc['error']['code']}")
    if args.apply and token:
        job = call("POST", f"/api/v1/playbooks/{pb['id']}/run?wait=120", target,
                   headers={"X-NetTools-Confirm": token,
                            "Idempotency-Key": f"demo-ntp-{grp['id']}"})[1]["data"]
        print(f"    confirmé par jeton -> job {job['id']} : {job['status']}")
    elif not args.apply:
        print("    (relancer avec --apply pour confirmer avec le jeton)")

    print("10. Historique et audit")
    for j in call("GET", "/api/v1/jobs?limit=5")[1]["data"]:
        print(f"    job {j['operation']:<16} {j['status']}")
    for e in call("GET", "/api/v1/logs/audit?limit=5", expect=(200, 403))[1].get("data") or []:
        print(f"    audit {e.get('action', ''):<24} {e.get('status', '')}")


if __name__ == "__main__":
    main()
