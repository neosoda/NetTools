import { useEffect, useMemo, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import {
  Plug, Power, Save, KeyRound, Copy, Ban, BookOpen, Activity, ListChecks, ShieldAlert,
  RefreshCw, Code2, StopCircle, Plus, Lock, Globe,
} from 'lucide-react'
import PageHeader from '../components/PageHeader'
import Button from '../components/Button'
import Input from '../components/Input'
import Modal from '../components/Modal'
import StatusBadge from '../components/StatusBadge'
import backend from '../lib/backend'
import { useToast } from '../components/Toast'
import { ClipboardSetText } from '../../wailsjs/runtime/runtime'
import { cn } from '../lib/utils'

type Tab = 'server' | 'keys' | 'activity' | 'audit' | 'examples'

const tabs: { id: Tab; label: string; icon: typeof Plug }[] = [
  { id: 'server', label: 'Serveur', icon: Power },
  { id: 'keys', label: 'Clés API', icon: KeyRound },
  { id: 'activity', label: 'Activité', icon: Activity },
  { id: 'audit', label: "Journal d'audit", icon: ShieldAlert },
  { id: 'examples', label: 'Exemples', icon: Code2 },
]

const presetLabels: Record<string, { label: string; help: string }> = {
  read: { label: 'Lecture seule', help: 'Consulter inventaire, sauvegardes, journaux.' },
  operator: { label: 'Opérateur', help: 'Lecture + scans, sauvegardes, audits, commandes.' },
  admin: { label: 'Administrateur', help: 'Toutes les opérations, y compris déploiements et gestion des clés.' },
  custom: { label: 'Personnalisé', help: 'Choisir chaque permission.' },
}

function Card({ title, dot = 'bg-blue-500', actions, children }: { title: string; dot?: string; actions?: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="bg-slate-900/40 backdrop-blur-md border border-white/[0.05] rounded-2xl shadow-xl overflow-hidden">
      <div className="px-6 py-4 border-b border-white/[0.04] flex justify-between items-center bg-slate-950/40">
        <h2 className="text-sm font-bold text-slate-200 uppercase tracking-widest flex items-center gap-2">
          <span className={cn('w-1.5 h-1.5 rounded-full', dot)} />
          {title}
        </h2>
        {actions}
      </div>
      <div className="p-6">{children}</div>
    </div>
  )
}

function fmtDate(v?: string | null) {
  if (!v) return '—'
  const d = new Date(v)
  return isNaN(d.getTime()) || d.getFullYear() < 2000 ? '—' : d.toLocaleString('fr-FR')
}

function CopyButton({ text, label = 'Copier' }: { text: string; label?: string }) {
  const { toast } = useToast()
  return (
    <Button size="sm" variant="ghost" className="bg-white/[0.03]" onClick={async () => {
      try { await ClipboardSetText(text) } catch { await navigator.clipboard?.writeText(text) }
      toast('Copié dans le presse-papiers', 'success')
    }}>
      <Copy className="w-3.5 h-3.5" /> {label}
    </Button>
  )
}

function CodeBlock({ title, code }: { title: string; code: string }) {
  return (
    <div className="rounded-xl border border-white/[0.06] bg-slate-950/60 overflow-hidden">
      <div className="flex items-center justify-between px-4 py-2 border-b border-white/[0.04]">
        <span className="text-xs font-semibold text-slate-400">{title}</span>
        <CopyButton text={code} />
      </div>
      <pre className="p-4 text-xs text-slate-300 font-mono overflow-x-auto whitespace-pre">{code}</pre>
    </div>
  )
}

export default function ApiPage() {
  const { toast } = useToast()
  const [tab, setTab] = useState<Tab>('server')
  const [cfg, setCfg] = useState<any>(null)
  const [cidrs, setCidrs] = useState('')
  const [showCreate, setShowCreate] = useState(false)
  const [createdKey, setCreatedKey] = useState<any>(null)
  const [confirmRevoke, setConfirmRevoke] = useState<string | null>(null)

  const { data: overview, refetch: refetchOverview } = useQuery({
    queryKey: ['api-overview'], queryFn: () => backend.GetAPIOverview(), refetchInterval: 5000,
  })
  const { data: keys = [], refetch: refetchKeys } = useQuery({ queryKey: ['api-keys'], queryFn: () => backend.ListAPIKeys() })
  const { data: scopes } = useQuery({ queryKey: ['api-scopes'], queryFn: () => backend.GetAPIScopes() })
  const { data: groups = [] } = useQuery({ queryKey: ['groups'], queryFn: () => backend.GetDeviceGroups() })
  const { data: requests = [] } = useQuery({
    queryKey: ['api-requests'], queryFn: () => backend.GetAPIRequests(200), enabled: tab === 'activity', refetchInterval: tab === 'activity' ? 3000 : false,
  })
  const { data: jobs = [], refetch: refetchJobs } = useQuery({
    queryKey: ['api-jobs'], queryFn: () => backend.GetAPIJobs(), enabled: tab === 'activity', refetchInterval: tab === 'activity' ? 3000 : false,
  })
  const { data: auditLogs = [] } = useQuery({
    queryKey: ['api-audit'], queryFn: () => backend.GetAuditLogs({ action: 'api', limit: 300, offset: 0 } as any), enabled: tab === 'audit', refetchInterval: tab === 'audit' ? 5000 : false,
  })

  const status: any = (overview as any)?.status
  useEffect(() => {
    if (overview && !cfg) {
      const c = (overview as any).config
      setCfg(c)
      setCidrs((c.allowed_cidrs || []).join(', '))
    }
  }, [overview, cfg])

  const saveMutation = useMutation({
    mutationFn: (c: any) => backend.SaveAPIConfig(c),
    onSuccess: (res: any) => {
      setCfg(res.config)
      refetchOverview()
      toast(res.status.running ? `API active sur ${res.status.base_url}` : 'API arrêtée', 'success')
    },
    onError: (e: any) => toast(String(e?.message || e), 'error'),
  })

  const save = (patch: any = {}) => {
    const next = { ...cfg, ...patch, allowed_cidrs: cidrs.split(',').map((s: string) => s.trim()).filter(Boolean) }
    saveMutation.mutate(next)
  }

  const revokeMutation = useMutation({
    mutationFn: (id: string) => backend.RevokeAPIKey(id),
    onSuccess: () => { refetchKeys(); toast('Clé révoquée', 'success') },
    onError: (e: any) => toast(String(e?.message || e), 'error'),
  })

  const baseURL = status?.base_url || 'http://127.0.0.1:8742'
  const running = Boolean(status?.running)

  return (
    <div className="flex flex-col h-full">
      <PageHeader
        title="API & intégrations"
        description="Pilotez NetTools par API REST, OpenAPI et MCP (agents IA, scripts, orchestrateurs)."
        actions={
          <>
            <span className={cn('flex items-center gap-2 text-xs font-bold px-3 py-1.5 rounded-full border',
              running ? 'text-emerald-400 bg-emerald-500/10 border-emerald-500/20' : 'text-slate-400 bg-slate-500/10 border-slate-500/20')}>
              <span className={cn('w-2 h-2 rounded-full', running ? 'bg-emerald-400 animate-pulse' : 'bg-slate-500')} />
              {running ? `En service · ${status?.address}` : 'Arrêtée'}
            </span>
            <Button variant="secondary" disabled={!running} onClick={() => backend.OpenAPIDocs().catch((e: any) => toast(String(e), 'error'))}>
              <BookOpen className="w-4 h-4" /> Documentation Swagger
            </Button>
          </>
        }
      />

      <div className="px-6 pt-4 flex gap-2 border-b border-white/[0.04]">
        {tabs.map(({ id, label, icon: Icon }) => (
          <button key={id} onClick={() => setTab(id)}
            className={cn('flex items-center gap-2 px-4 py-2.5 text-sm font-medium rounded-t-xl border-b-2 transition-colors',
              tab === id ? 'border-blue-500 text-blue-400 bg-blue-500/5' : 'border-transparent text-slate-400 hover:text-slate-200')}>
            <Icon className="w-4 h-4" /> {label}
          </button>
        ))}
      </div>

      <div className="flex-1 overflow-auto p-6 space-y-6 max-w-6xl mx-auto w-full">
        {tab === 'server' && cfg && (
          <>
            <Card title="Serveur API" actions={
              <Button size="sm" variant={cfg.enabled ? 'danger' : 'primary'} loading={saveMutation.isPending} onClick={() => save({ enabled: !cfg.enabled })}>
                <Power className="w-3.5 h-3.5" /> {cfg.enabled ? 'Désactiver' : 'Activer'}
              </Button>
            }>
              {status?.last_error && (
                <p className="mb-4 text-sm text-red-400 bg-red-500/10 border border-red-500/20 rounded-lg px-3 py-2">{status.last_error}</p>
              )}
              <div className="grid grid-cols-2 gap-5">
                <Input label="Adresse d'écoute" value={cfg.listen_address} onChange={e => setCfg({ ...cfg, listen_address: e.target.value })} />
                <Input label="Port" type="number" value={cfg.port} onChange={e => setCfg({ ...cfg, port: parseInt(e.target.value, 10) || 0 })} />
                <Input label="Requêtes / minute / clé" type="number" value={cfg.rate_limit_per_minute} onChange={e => setCfg({ ...cfg, rate_limit_per_minute: parseInt(e.target.value, 10) || 0 })} />
                <Input label="Tâches simultanées max" type="number" value={cfg.max_concurrent_jobs} onChange={e => setCfg({ ...cfg, max_concurrent_jobs: parseInt(e.target.value, 10) || 0 })} />
              </div>
              <div className="mt-5 p-4 rounded-xl border border-white/[0.05] bg-slate-950/30 space-y-4">
                <p className="text-xs text-slate-400 flex items-center gap-2"><Globe className="w-3.5 h-3.5" />
                  Par défaut l'API n'écoute que sur 127.0.0.1. Une adresse distante exige un certificat TLS.
                </p>
                <div className="grid grid-cols-2 gap-5">
                  <Input label="Certificat TLS (PEM)" placeholder="C:\\certs\\nettools.crt" value={cfg.tls_cert_file || ''} onChange={e => setCfg({ ...cfg, tls_cert_file: e.target.value })} />
                  <Input label="Clé privée TLS (PEM)" placeholder="C:\\certs\\nettools.key" value={cfg.tls_key_file || ''} onChange={e => setCfg({ ...cfg, tls_key_file: e.target.value })} />
                </div>
                <Input label="Réseaux clients autorisés (CIDR, séparés par des virgules)" placeholder="192.0.2.0/24, 198.51.100.10/32" value={cidrs} onChange={e => setCidrs(e.target.value)} />
              </div>
              <label className="mt-5 flex items-start gap-3 rounded-lg border border-amber-500/20 bg-amber-500/5 px-3 py-3 text-sm text-slate-300">
                <input type="checkbox" className="mt-0.5 h-4 w-4 accent-amber-400" checked={!cfg.disable_confirmation}
                  onChange={e => setCfg({ ...cfg, disable_confirmation: !e.target.checked })} />
                <span>
                  <span className="block font-medium text-slate-200">Exiger une confirmation pour les opérations destructrices</span>
                  <span className="text-xs text-slate-500">Suppressions, déploiements de playbooks et commandes de configuration exigent confirm=true, après un aperçu (dry-run). Recommandé.</span>
                </span>
              </label>
              <div className="pt-5">
                <Button variant="primary" loading={saveMutation.isPending} onClick={() => save()}>
                  <Save className="w-4 h-4" /> Enregistrer et appliquer
                </Button>
              </div>
            </Card>

            <Card title="Points d'accès" dot="bg-emerald-500">
              <div className="space-y-3">
                {[
                  ['API REST', `${baseURL}/api/v1`],
                  ['Swagger UI', `${baseURL}/api/docs/`],
                  ['OpenAPI 3.1', `${baseURL}/api/v1/openapi.json`],
                  ['Serveur MCP', `${baseURL}/mcp`],
                  ['Capacités (agents IA)', `${baseURL}/api/v1/capabilities`],
                ].map(([label, url]) => (
                  <div key={label} className="flex items-center justify-between gap-4 px-4 py-2.5 rounded-xl bg-slate-950/40 border border-white/[0.04]">
                    <span className="text-xs font-semibold text-slate-400 w-48">{label}</span>
                    <code className="flex-1 text-xs text-blue-300 font-mono truncate">{url}</code>
                    <CopyButton text={url} />
                  </div>
                ))}
              </div>
              <div className="grid grid-cols-4 gap-4 mt-6">
                {[
                  ['Opérations', status?.operations ?? 0],
                  ['Requêtes traitées', status?.total_requests ?? 0],
                  ['Requêtes en cours', status?.in_flight ?? 0],
                  ['Clients SSE', status?.sse_clients ?? 0],
                ].map(([label, value]) => (
                  <div key={label as string} className="rounded-xl bg-slate-950/40 border border-white/[0.04] px-4 py-3">
                    <p className="text-[11px] uppercase tracking-wider text-slate-500 font-bold">{label}</p>
                    <p className="text-2xl font-bold text-slate-100 mt-1">{value as number}</p>
                  </div>
                ))}
              </div>
            </Card>
          </>
        )}

        {tab === 'keys' && (
          <Card title={`Clés API (${(keys as any[]).filter((k: any) => k.active).length} actives)`} dot="bg-indigo-500"
            actions={<Button size="sm" variant="primary" onClick={() => setShowCreate(true)}><Plus className="w-3.5 h-3.5" /> Nouvelle clé</Button>}>
            {(keys as any[]).length === 0 ? (
              <p className="text-sm text-slate-500 text-center py-8">Aucune clé. Créez une clé pour chaque script, agent IA ou application.</p>
            ) : (
              <table className="w-full text-sm">
                <thead><tr className="text-slate-400 border-b border-white/[0.04] text-[11px] uppercase tracking-wider">
                  <th className="text-left py-2 px-3">Nom</th><th className="text-left py-2 px-3">Préfixe</th>
                  <th className="text-left py-2 px-3">Permissions</th><th className="text-left py-2 px-3">Groupes</th>
                  <th className="text-left py-2 px-3">Dernière utilisation</th><th className="text-left py-2 px-3">État</th><th />
                </tr></thead>
                <tbody className="divide-y divide-white/[0.03]">
                  {(keys as any[]).map((k: any) => (
                    <tr key={k.id} className={cn(!k.active && 'opacity-50')}>
                      <td className="py-2.5 px-3 font-semibold text-slate-200">{k.name}</td>
                      <td className="py-2.5 px-3 font-mono text-xs text-slate-400">{k.prefix}</td>
                      <td className="py-2.5 px-3 text-xs text-slate-300 max-w-xs">
                        {k.scopes.includes('*') ? <span className="text-amber-300 font-semibold">Administrateur (*)</span> : `${k.scopes.length} permission(s)`}
                        <span className="block text-[10px] text-slate-500 truncate" title={k.scopes.join(', ')}>{k.scopes.join(', ')}</span>
                      </td>
                      <td className="py-2.5 px-3 text-xs text-slate-400">
                        {k.allowed_group_ids.length === 0 ? 'Tous' : k.allowed_group_ids.map((id: string) => (groups as any[]).find((g: any) => g.id === id)?.name || id).join(', ')}
                      </td>
                      <td className="py-2.5 px-3 text-xs text-slate-400">{fmtDate(k.last_used_at)}{k.last_used_ip && <span className="block text-[10px] text-slate-500">{k.last_used_ip}</span>}</td>
                      <td className="py-2.5 px-3"><StatusBadge status={k.active ? 'online' : (k.revoked_at ? 'cancelled' : 'offline')} /></td>
                      <td className="py-2.5 px-3 text-right">
                        {k.active && (confirmRevoke === k.id ? (
                          <span className="inline-flex gap-1">
                            <Button size="sm" variant="danger" onClick={() => { revokeMutation.mutate(k.id); setConfirmRevoke(null) }}>Confirmer</Button>
                            <Button size="sm" variant="ghost" onClick={() => setConfirmRevoke(null)}>Annuler</Button>
                          </span>
                        ) : (
                          <Button size="sm" variant="ghost" className="text-red-400" onClick={() => setConfirmRevoke(k.id)}><Ban className="w-3.5 h-3.5" /> Révoquer</Button>
                        ))}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </Card>
        )}

        {tab === 'activity' && (
          <>
            <Card title="Tâches API" dot="bg-amber-500" actions={<Button size="sm" variant="ghost" onClick={() => refetchJobs()}><RefreshCw className="w-3.5 h-3.5" /></Button>}>
              {(jobs as any[]).length === 0 ? <p className="text-sm text-slate-500 text-center py-6">Aucune tâche lancée par l'API.</p> : (
                <table className="w-full text-sm">
                  <thead><tr className="text-slate-400 border-b border-white/[0.04] text-[11px] uppercase tracking-wider">
                    <th className="text-left py-2 px-3">Opération</th><th className="text-left py-2 px-3">Clé</th><th className="text-left py-2 px-3">Progression</th>
                    <th className="text-left py-2 px-3">Statut</th><th className="text-left py-2 px-3">Créée</th><th />
                  </tr></thead>
                  <tbody className="divide-y divide-white/[0.03]">
                    {(jobs as any[]).map((j: any) => (
                      <tr key={j.id}>
                        <td className="py-2 px-3 font-mono text-xs text-slate-200">{j.operation}</td>
                        <td className="py-2 px-3 text-xs text-slate-400">{j.key_name || '—'} <span className="text-slate-600">{j.source}</span></td>
                        <td className="py-2 px-3 w-48">
                          <div className="h-1.5 rounded-full bg-slate-800 overflow-hidden"><div className="h-full bg-blue-500 transition-all" style={{ width: `${j.percent}%` }} /></div>
                          <span className="text-[10px] text-slate-500">{j.percent}% {j.total ? `· ${j.done}/${j.total}` : ''}</span>
                        </td>
                        <td className="py-2 px-3"><StatusBadge status={j.status === 'succeeded' ? 'success' : j.status} /></td>
                        <td className="py-2 px-3 text-xs text-slate-400">{fmtDate(j.created_at)}</td>
                        <td className="py-2 px-3 text-right">
                          {(j.status === 'running' || j.status === 'queued') && (
                            <Button size="sm" variant="ghost" className="text-red-400" onClick={() => backend.CancelAPIJob(j.id).then(() => refetchJobs())}>
                              <StopCircle className="w-3.5 h-3.5" /> Annuler
                            </Button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </Card>
            <Card title="Dernières requêtes" dot="bg-cyan-500">
              {(requests as any[]).length === 0 ? <p className="text-sm text-slate-500 text-center py-6">Aucune requête depuis le démarrage.</p> : (
                <div className="max-h-[480px] overflow-auto">
                  <table className="w-full text-xs">
                    <thead className="sticky top-0 bg-slate-900"><tr className="text-slate-400 border-b border-white/[0.04] uppercase tracking-wider text-[10px]">
                      <th className="text-left py-2 px-2">Heure</th><th className="text-left py-2 px-2">Clé</th><th className="text-left py-2 px-2">Requête</th>
                      <th className="text-left py-2 px-2">Opération</th><th className="text-right py-2 px-2">Statut</th><th className="text-right py-2 px-2">Durée</th><th className="text-left py-2 px-2">Source</th>
                    </tr></thead>
                    <tbody className="divide-y divide-white/[0.03] font-mono">
                      {(requests as any[]).map((r: any) => (
                        <tr key={r.request_id}>
                          <td className="py-1.5 px-2 text-slate-500">{new Date(r.time).toLocaleTimeString('fr-FR')}</td>
                          <td className="py-1.5 px-2 text-slate-300">{r.key_name || '—'}</td>
                          <td className="py-1.5 px-2 text-slate-300">{r.method} {r.path}</td>
                          <td className="py-1.5 px-2 text-blue-300">{r.operation}{r.dry_run ? ' (dry-run)' : ''}</td>
                          <td className={cn('py-1.5 px-2 text-right font-bold', r.status >= 400 ? 'text-red-400' : 'text-emerald-400')}>{r.status}</td>
                          <td className="py-1.5 px-2 text-right text-slate-500">{r.duration_ms} ms</td>
                          <td className="py-1.5 px-2 text-slate-500">{r.remote} · {r.source}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Card>
          </>
        )}

        {tab === 'audit' && (
          <Card title="Journal d'audit de l'API" dot="bg-red-500">
            <p className="text-xs text-slate-500 mb-4">Actions de modification, d'exécution, refus d'accès et gestion des clés. Les secrets ne sont jamais journalisés.</p>
            <div className="max-h-[560px] overflow-auto">
              <table className="w-full text-xs">
                <thead className="sticky top-0 bg-slate-900"><tr className="text-slate-400 border-b border-white/[0.04] uppercase tracking-wider text-[10px]">
                  <th className="text-left py-2 px-2">Date</th><th className="text-left py-2 px-2">Action</th><th className="text-left py-2 px-2">Statut</th><th className="text-left py-2 px-2">Détails</th>
                </tr></thead>
                <tbody className="divide-y divide-white/[0.03]">
                  {(auditLogs as any[]).filter((l: any) => l.action.startsWith('api')).map((l: any) => (
                    <tr key={l.id}>
                      <td className="py-1.5 px-2 text-slate-500 whitespace-nowrap">{fmtDate(l.created_at)}</td>
                      <td className="py-1.5 px-2 font-mono text-blue-300">{l.action}</td>
                      <td className="py-1.5 px-2"><StatusBadge status={l.status === 'failure' ? 'failed' : l.status} /></td>
                      <td className="py-1.5 px-2 font-mono text-slate-400 break-all">{l.details}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Card>
        )}

        {tab === 'examples' && <Examples baseURL={baseURL} />}
      </div>

      <CreateKeyModal open={showCreate} onClose={() => setShowCreate(false)} scopes={scopes} groups={groups as any[]}
        onCreated={(k: any) => { setShowCreate(false); setCreatedKey(k); refetchKeys() }} />

      <Modal open={Boolean(createdKey)} onClose={() => setCreatedKey(null)} title="Clé API créée" size="lg">
        {createdKey && (
          <div className="space-y-4">
            <p className="text-sm text-amber-300 flex items-center gap-2"><Lock className="w-4 h-4" /> Copiez cette clé maintenant : elle ne sera plus jamais affichée.</p>
            <div className="flex items-center gap-2 p-3 rounded-xl bg-slate-950/70 border border-white/[0.06]">
              <code className="flex-1 text-xs font-mono text-emerald-300 break-all">{createdKey.key}</code>
              <CopyButton text={createdKey.key} />
            </div>
            <p className="text-xs text-slate-400">Utilisation : en-tête <code className="text-blue-300">Authorization: Bearer &lt;clé&gt;</code>. Permissions : {createdKey.info.scopes.join(', ')}.</p>
            <div className="flex justify-end"><Button variant="primary" onClick={() => setCreatedKey(null)}>J'ai copié la clé</Button></div>
          </div>
        )}
      </Modal>
    </div>
  )
}

function CreateKeyModal({ open, onClose, onCreated, scopes, groups }: any) {
  const { toast } = useToast()
  const [name, setName] = useState('')
  const [preset, setPreset] = useState('read')
  const [custom, setCustom] = useState<string[]>([])
  const [restrict, setRestrict] = useState<string[]>([])
  const [expires, setExpires] = useState(0)

  useEffect(() => { if (open) { setName(''); setPreset('read'); setCustom([]); setRestrict([]); setExpires(0) } }, [open])

  const mutation = useMutation({
    mutationFn: () => backend.CreateAPIKey({ name, scopes: preset === 'custom' ? custom : [preset], allowed_group_ids: restrict, expires_in_days: expires } as any),
    onSuccess: onCreated,
    onError: (e: any) => toast(String(e?.message || e), 'error'),
  })

  const toggle = (list: string[], v: string) => list.includes(v) ? list.filter(x => x !== v) : [...list, v]

  return (
    <Modal open={open} onClose={onClose} title="Nouvelle clé API" size="xl">
      <div className="space-y-5">
        <div className="grid grid-cols-2 gap-5">
          <Input label="Nom (application, agent, script)" value={name} onChange={e => setName(e.target.value)} placeholder="ex. Agent IA supervision" />
          <Input label="Expiration (jours, 0 = jamais)" type="number" value={expires} onChange={e => setExpires(parseInt(e.target.value, 10) || 0)} />
        </div>
        <div>
          <p className="text-xs font-semibold text-slate-300 mb-2">Profil de permissions</p>
          <div className="grid grid-cols-4 gap-3">
            {Object.entries(presetLabels).map(([id, p]) => (
              <button key={id} onClick={() => setPreset(id)}
                className={cn('text-left p-3 rounded-xl border transition-colors', preset === id ? 'border-blue-500 bg-blue-500/10' : 'border-white/[0.06] bg-slate-950/40 hover:border-slate-600')}>
                <span className="block text-sm font-semibold text-slate-200">{p.label}</span>
                <span className="block text-[11px] text-slate-500 mt-1">{p.help}</span>
              </button>
            ))}
          </div>
        </div>
        {preset === 'custom' && scopes && (
          <div className="grid grid-cols-2 gap-2 max-h-56 overflow-auto p-1">
            {scopes.scopes.map((s: any) => (
              <label key={s.scope} className="flex items-start gap-2 text-xs text-slate-300 p-2 rounded-lg hover:bg-white/[0.02]">
                <input type="checkbox" className="mt-0.5 accent-blue-500" checked={custom.includes(s.scope)} onChange={() => setCustom(toggle(custom, s.scope))} />
                <span><span className="font-mono text-blue-300">{s.scope}</span><span className="block text-slate-500">{s.description}</span></span>
              </label>
            ))}
          </div>
        )}
        <div>
          <p className="text-xs font-semibold text-slate-300 mb-2 flex items-center gap-2"><ListChecks className="w-3.5 h-3.5" /> Restreindre à des groupes d'équipements (facultatif)</p>
          {groups.length === 0 ? <p className="text-xs text-slate-500">Aucun groupe défini : la clé aura accès à tout l'inventaire.</p> : (
            <div className="flex flex-wrap gap-2">
              {groups.map((g: any) => (
                <button key={g.id} onClick={() => setRestrict(toggle(restrict, g.id))}
                  className={cn('px-3 py-1.5 rounded-full text-xs border', restrict.includes(g.id) ? 'border-blue-500 bg-blue-500/15 text-blue-300' : 'border-white/[0.08] text-slate-400')}>
                  {g.name}
                </button>
              ))}
            </div>
          )}
          {restrict.length > 0 && <p className="text-[11px] text-slate-500 mt-2">Une clé restreinte n'accède qu'aux opérations portant sur les équipements de ces groupes.</p>}
        </div>
        <div className="flex justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>Annuler</Button>
          <Button variant="primary" loading={mutation.isPending} disabled={!name.trim() || (preset === 'custom' && custom.length === 0)} onClick={() => mutation.mutate()}>
            <KeyRound className="w-4 h-4" /> Créer la clé
          </Button>
        </div>
      </div>
    </Modal>
  )
}

function Examples({ baseURL }: { baseURL: string }) {
  const ex = useMemo(() => ({
    curl: `# Inventaire\ncurl -s -H "Authorization: Bearer $NETTOOLS_API_KEY" ${baseURL}/api/v1/devices\n\n# Sauvegarde d'un groupe (attend jusqu'à 60 s)\ncurl -s -X POST -H "Authorization: Bearer $NETTOOLS_API_KEY" -H "Content-Type: application/json" \\\n  -d '{"group_id":"<GROUP_ID>"}' "${baseURL}/api/v1/backups/run?wait=60"\n\n# Suivi temps réel d'une tâche (SSE)\ncurl -N -H "Authorization: Bearer $NETTOOLS_API_KEY" ${baseURL}/api/v1/jobs/<JOB_ID>/events`,
    powershell: `$h = @{ Authorization = "Bearer $env:NETTOOLS_API_KEY" }\n$api = "${baseURL}/api/v1"\n\n# Inventaire\n(Invoke-RestMethod "$api/devices" -Headers $h).data | Format-Table ip, hostname, vendor\n\n# Simulation puis déploiement d'un playbook\n$body = @{ group_id = "<GROUP_ID>" } | ConvertTo-Json\nInvoke-RestMethod "$api/playbooks/<PLAYBOOK_ID>/run?dry_run=true" -Method Post -Headers $h -Body $body -ContentType "application/json"\n$job = Invoke-RestMethod "$api/playbooks/<PLAYBOOK_ID>/run?confirm=true" -Method Post -Headers $h -Body $body -ContentType "application/json"\nInvoke-RestMethod "$api/jobs/$($job.data.id)?wait_seconds=60" -Headers $h`,
    python: `import os, requests\napi = "${baseURL}/api/v1"\ns = requests.Session()\ns.headers["Authorization"] = f"Bearer {os.environ['NETTOOLS_API_KEY']}"\n\ndevices = s.get(f"{api}/devices", params={"vendor": "cisco"}).json()["data"]\njob = s.post(f"{api}/commands/run", json={"device_ids": [d["id"] for d in devices], "commands": ["show version"]}).json()["data"]\nresult = s.get(f"{api}/jobs/{job['id']}", params={"wait_seconds": 60}).json()["data"]\nprint(result["status"], result["result"])`,
    mcp: `{\n  "mcpServers": {\n    "nettools": {\n      "type": "http",\n      "url": "${baseURL}/mcp",\n      "headers": { "Authorization": "Bearer <VOTRE_CLE_API>" }\n    }\n  }\n}\n\n// Clients MCP « stdio » uniquement :\n// commande : "C:\\\\Program Files\\\\NetTools\\\\NetTools.exe"  arguments : ["--mcp-stdio", "--url", "${baseURL}"]\n// variable d'environnement : NETTOOLS_API_KEY=<VOTRE_CLE_API>`,
  }), [baseURL])
  return (
    <div className="space-y-5">
      <CodeBlock title="cURL" code={ex.curl} />
      <CodeBlock title="PowerShell" code={ex.powershell} />
      <CodeBlock title="Python (requests)" code={ex.python} />
      <CodeBlock title="Configuration MCP (Claude, Codex, Gemini, Cursor…)" code={ex.mcp} />
    </div>
  )
}
