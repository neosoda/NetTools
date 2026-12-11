import { Fragment, useMemo, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import {
  Check, Copy, X, RefreshCw, StopCircle, Stethoscope, ShieldCheck, ShieldAlert, Trash2, CircleAlert, CircleCheck, TriangleAlert,
} from 'lucide-react'
import Button from '../components/Button'
import Input from '../components/Input'
import StatusBadge from '../components/StatusBadge'
import backend from '../lib/backend'
import { useToast } from '../components/Toast'
import { ClipboardSetText } from '../../wailsjs/runtime/runtime'
import { cn } from '../lib/utils'

export function Card({ title, dot = 'bg-blue-500', actions, children }: { title: string; dot?: string; actions?: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="bg-slate-900/40 border border-white/[0.05] rounded-2xl overflow-hidden">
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

export function fmtDate(v?: string | null) {
  if (!v) return '—'
  const d = new Date(v)
  return isNaN(d.getTime()) || d.getFullYear() < 2000 ? '—' : d.toLocaleString('fr-FR')
}

function fmtDuration(seconds: number) {
  if (!seconds) return '—'
  const d = Math.floor(seconds / 86400), h = Math.floor((seconds % 86400) / 3600), m = Math.floor((seconds % 3600) / 60)
  return d ? `${d} j ${h} h` : h ? `${h} h ${m} min` : `${m} min`
}

export function CopyButton({ text, label = 'Copier' }: { text: string; label?: string }) {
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

export function CodeBlock({ title, code, note }: { title: string; code: string; note?: string }) {
  return (
    <div className="rounded-xl border border-white/[0.06] bg-slate-950/60 overflow-hidden">
      <div className="flex items-center justify-between px-4 py-2 border-b border-white/[0.04]">
        <span className="text-xs font-semibold text-slate-400">{title}</span>
        <CopyButton text={code} />
      </div>
      {note && <p className="px-4 pt-3 text-[11px] text-slate-500">{note}</p>}
      <pre className="p-4 text-xs text-slate-300 font-mono overflow-x-auto whitespace-pre">{code}</pre>
    </div>
  )
}

const modeLabel: Record<string, string> = { desktop: 'Application de bureau', headless: 'Sans interface', service: 'Service Windows' }

function Metric({ label, value, hint, tone }: { label: string; value: React.ReactNode; hint?: string; tone?: 'warn' | 'bad' }) {
  return (
    <div className="rounded-xl bg-slate-950/40 border border-white/[0.04] px-4 py-3">
      <p className="text-[11px] uppercase tracking-wider text-slate-500 font-bold">{label}</p>
      <p className={cn('text-xl font-semibold mt-1 tabular-nums', tone === 'bad' ? 'text-red-300' : tone === 'warn' ? 'text-amber-300' : 'text-slate-100')}>{value}</p>
      {hint && <p className="text-[11px] text-slate-500 mt-0.5 truncate" title={hint}>{hint}</p>}
    </div>
  )
}

// ─── Overview ────────────────────────────────────────────────

export function OverviewPanel({ baseURL, running }: { baseURL: string; running: boolean }) {
  const { data: st } = useQuery({ queryKey: ['engine-status'], queryFn: () => backend.GetEngineStatus(), refetchInterval: 4000 })
  const e: any = st?.engine ?? {}
  const jobs: Record<string, number> = (st?.jobs as any) ?? {}
  const activeJobs = (jobs.running ?? 0) + (jobs.queued ?? 0)
  return (
    <>
      <Card title="Moteur" dot="bg-emerald-500">
        <div className="grid grid-cols-4 gap-4">
          <Metric label="Mode" value={modeLabel[e.mode] ?? e.mode ?? '—'} hint={`PID ${e.pid ?? '—'} · version ${st?.version ?? '—'}`} />
          <Metric label="En service depuis" value={fmtDuration(e.uptime_seconds)} hint={fmtDate(e.started_at)} />
          <Metric label="Base de données" value={e.database === 'ok' ? 'Opérationnelle' : 'Indisponible'} tone={e.database === 'ok' ? undefined : 'bad'} hint="SQLite WAL" />
          <Metric label="Planificateur" value={e.scheduler === 'running' ? 'Actif' : 'Arrêté'} hint={`${e.scheduled_jobs ?? 0} tâche(s) planifiée(s)`} tone={e.scheduler === 'running' ? undefined : 'warn'} />
          <Metric label="Tâches API actives" value={activeJobs} hint={`${jobs.succeeded ?? 0} réussie(s), ${jobs.failed ?? 0} en échec`} />
          <Metric label="Approbations en attente" value={st?.pending_approvals ?? 0} tone={(st?.pending_approvals ?? 0) > 0 ? 'warn' : undefined} />
          <Metric label="Clés d'hôte SSH à examiner" value={e.ssh_host_keys_to_review ?? 0} tone={(e.ssh_host_keys_to_review ?? 0) > 0 ? 'warn' : undefined} hint={`politique ${e.ssh_host_key_policy ?? '—'}`} />
          <Metric label="Mémoire" value={`${(st?.memory_mb ?? 0).toFixed(0)} Mo`} hint={`${st?.goroutines ?? 0} goroutines`} />
        </div>
        {(e.running_tasks ?? []).length > 0 && (
          <p className="mt-4 text-xs text-slate-400">Tâches du moteur en cours : <span className="font-mono text-blue-300">{e.running_tasks.join(', ')}</span></p>
        )}
      </Card>

      <Card title="Clients API et MCP (15 dernières minutes)" dot="bg-cyan-500">
        {!running ? <p className="text-sm text-slate-500">API arrêtée : aucun client ne peut se connecter.</p> :
          (st?.clients ?? []).length === 0 ? <p className="text-sm text-slate-500">Aucun client récent.</p> : (
            <table className="w-full text-sm">
              <thead><tr className="text-slate-400 border-b border-white/[0.04] text-[11px] uppercase tracking-wider">
                <th className="text-left py-2 px-3">Clé</th><th className="text-left py-2 px-3">Protocole</th><th className="text-left py-2 px-3">Adresse</th>
                <th className="text-right py-2 px-3">Requêtes</th><th className="text-right py-2 px-3">Erreurs</th><th className="text-left py-2 px-3">Dernière activité</th>
              </tr></thead>
              <tbody className="divide-y divide-white/[0.03]">
                {(st?.clients ?? []).map((c: any) => (
                  <tr key={c.key_id + c.source + c.remote}>
                    <td className="py-2 px-3 text-slate-200">{c.key_name || '—'}</td>
                    <td className="py-2 px-3"><span className={cn('text-[11px] font-bold px-2 py-0.5 rounded border', c.source === 'mcp' ? 'text-violet-300 border-violet-500/30 bg-violet-500/10' : 'text-blue-300 border-blue-500/30 bg-blue-500/10')}>{c.source.toUpperCase()}</span></td>
                    <td className="py-2 px-3 font-mono text-xs text-slate-400">{c.remote}</td>
                    <td className="py-2 px-3 text-right tabular-nums">{c.requests}</td>
                    <td className={cn('py-2 px-3 text-right tabular-nums', c.errors ? 'text-amber-300' : 'text-slate-500')}>{c.errors}</td>
                    <td className="py-2 px-3 text-xs text-slate-400">{fmtDate(c.last_seen)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
      </Card>

      <Card title="Points d'accès" dot="bg-blue-500">
        <div className="space-y-2">
          {[
            ['API REST', `${baseURL}/api/v1`],
            ['Serveur MCP (HTTP)', `${baseURL}/mcp`],
            ['OpenAPI 3.1', `${baseURL}/api/v1/openapi.json`],
            ['Capacités (agents IA)', `${baseURL}/api/v1/capabilities`],
            ['État du moteur', `${baseURL}/api/v1/engine`],
            ['Métriques (Prometheus)', `${baseURL}/api/v1/metrics`],
            ['Santé (sans clé)', `${baseURL}/api/v1/health`],
          ].map(([label, url]) => (
            <div key={label} className="flex items-center justify-between gap-4 px-4 py-2 rounded-xl bg-slate-950/40 border border-white/[0.04]">
              <span className="text-xs font-semibold text-slate-400 w-48">{label}</span>
              <code className="flex-1 text-xs text-blue-300 font-mono truncate">{url}</code>
              <CopyButton text={url} />
            </div>
          ))}
        </div>
      </Card>
    </>
  )
}

// ─── Jobs ────────────────────────────────────────────────────

const jobStatusBadge: Record<string, string> = { succeeded: 'success', interrupted: 'suspect' }
const jobFilters = ['', 'running', 'queued', 'succeeded', 'failed', 'cancelled', 'interrupted']
const jobFilterLabel: Record<string, string> = { '': 'Toutes', running: 'En cours', queued: 'En file', succeeded: 'Réussies', failed: 'En échec', cancelled: 'Annulées', interrupted: 'Interrompues' }

export function JobsPanel() {
  const [filter, setFilter] = useState('')
  const [open, setOpen] = useState<string | null>(null)
  const { data: jobs = [], refetch } = useQuery({ queryKey: ['api-jobs'], queryFn: () => backend.GetAPIJobs(), refetchInterval: 2000 })
  const list = (jobs as any[]).filter(j => !filter || j.status === filter)
  const active = (jobs as any[]).filter(j => j.status === 'running' || j.status === 'queued')
  return (
    <>
      {active.length > 0 && (
        <Card title={`En cours (${active.length})`} dot="bg-blue-500">
          <div className="space-y-3">
            {active.map((j: any) => (
              <div key={j.id} className="flex items-center gap-4">
                <div className="w-56 shrink-0">
                  <p className="font-mono text-xs text-slate-200">{j.operation}</p>
                  <p className="text-[11px] text-slate-500">{j.key_name || 'interface'} · {j.source || '—'}</p>
                </div>
                <div className="flex-1">
                  <div className="h-2 rounded-full bg-slate-800 overflow-hidden"><div className="h-full bg-blue-500 transition-all duration-500" style={{ width: `${j.percent}%` }} /></div>
                  <p className="text-[11px] text-slate-400 mt-1 truncate">{j.percent}%{j.total ? ` · ${j.done}/${j.total}` : ''}{j.message ? ` · ${j.message}` : ''}</p>
                </div>
                <Button size="sm" variant="ghost" className="text-red-400" onClick={() => backend.CancelAPIJob(j.id).then(() => refetch())}>
                  <StopCircle className="w-3.5 h-3.5" /> Annuler
                </Button>
              </div>
            ))}
          </div>
        </Card>
      )}
      <Card title="Historique des tâches" dot="bg-amber-500" actions={
        <div className="flex items-center gap-1">
          {jobFilters.map(f => (
            <button key={f} onClick={() => setFilter(f)} className={cn('px-2.5 py-1 rounded-md text-[11px] font-semibold', filter === f ? 'bg-blue-500/15 text-blue-300' : 'text-slate-500 hover:text-slate-300')}>{jobFilterLabel[f]}</button>
          ))}
          <Button size="sm" variant="ghost" onClick={() => refetch()}><RefreshCw className="w-3.5 h-3.5" /></Button>
        </div>
      }>
        <p className="text-xs text-slate-500 mb-3">L'historique est conservé dans la base et survit aux redémarrages. « Interrompue » : le moteur s'est arrêté pendant la tâche ; elle n'est jamais relancée automatiquement, vérifiez l'état des équipements.</p>
        {list.length === 0 ? <p className="text-sm text-slate-500 text-center py-6">Aucune tâche.</p> : (
          <table className="w-full text-sm">
            <thead><tr className="text-slate-400 border-b border-white/[0.04] text-[11px] uppercase tracking-wider">
              <th className="text-left py-2 px-3">Opération</th><th className="text-left py-2 px-3">Clé</th><th className="text-left py-2 px-3">Statut</th>
              <th className="text-left py-2 px-3">Créée</th><th className="text-left py-2 px-3">Durée</th>
            </tr></thead>
            <tbody className="divide-y divide-white/[0.03]">
              {list.slice(0, 200).map((j: any) => {
                const dur = j.started_at && j.finished_at ? (new Date(j.finished_at).getTime() - new Date(j.started_at).getTime()) / 1000 : 0
                return (
                  <Fragment key={j.id}>
                    <tr className="cursor-pointer hover:bg-white/[0.02]" onClick={() => setOpen(open === j.id ? null : j.id)}>
                      <td className="py-2 px-3 font-mono text-xs text-slate-200">{j.operation}</td>
                      <td className="py-2 px-3 text-xs text-slate-400">{j.key_name || '—'} <span className="text-slate-600">{j.source}</span></td>
                      <td className="py-2 px-3"><StatusBadge status={jobStatusBadge[j.status] ?? j.status} /></td>
                      <td className="py-2 px-3 text-xs text-slate-400">{fmtDate(j.created_at)}</td>
                      <td className="py-2 px-3 text-xs text-slate-400 tabular-nums">{dur ? `${dur.toFixed(1)} s` : '—'}</td>
                    </tr>
                    {open === j.id && (
                      <tr><td colSpan={5} className="px-3 pb-3">
                        {j.error && <p className="text-xs text-red-300 mb-2">{j.error.code} : {j.error.message}</p>}
                        {j.result_truncated && <p className="text-xs text-amber-300 mb-2">Résultat trop volumineux : seul un aperçu est conservé.</p>}
                        <pre className="text-[11px] font-mono text-slate-400 bg-slate-950/60 rounded-lg p-3 max-h-64 overflow-auto whitespace-pre-wrap">{JSON.stringify(j.result ?? j.error ?? {}, null, 2)}</pre>
                      </td></tr>
                    )}
                  </Fragment>
                )
              })}
            </tbody>
          </table>
        )}
      </Card>
    </>
  )
}

// ─── Approvals ───────────────────────────────────────────────

export function ApprovalsPanel() {
  const { toast } = useToast()
  const { data: pending = [], refetch } = useQuery({ queryKey: ['api-approvals', 'pending'], queryFn: () => backend.GetAPIApprovals('pending'), refetchInterval: 3000 })
  const { data: all = [] } = useQuery({ queryKey: ['api-approvals', 'all'], queryFn: () => backend.GetAPIApprovals(''), refetchInterval: 10000 })
  const decide = useMutation({
    mutationFn: ({ token, approve }: { token: string; approve: boolean }) => backend.DecideAPIApproval(token, approve),
    onSuccess: (_: any, v) => { refetch(); toast(v.approve ? 'Opération approuvée : le client peut l\'exécuter une fois' : 'Opération refusée', 'success') },
    onError: (e: any) => toast(String(e?.message || e), 'error'),
  })
  const history = (all as any[]).filter(a => a.status !== 'pending').slice(0, 50)
  return (
    <>
      <Card title={`Demandes à examiner (${(pending as any[]).length})`} dot="bg-amber-500">
        <p className="text-xs text-slate-500 mb-4">Les clés marquées « approbation requise » (par exemple un agent IA) ne peuvent exécuter aucune opération destructrice sans votre accord. Une approbation ne vaut que pour la requête exacte affichée (mêmes paramètres, mêmes équipements) et une seule exécution.</p>
        {(pending as any[]).length === 0 ? <p className="text-sm text-slate-500 text-center py-6">Aucune demande en attente.</p> : (
          <div className="space-y-4">
            {(pending as any[]).map((a: any) => (
              <div key={a.token} className="rounded-xl border border-amber-500/20 bg-amber-500/[0.03] p-4">
                <div className="flex items-start justify-between gap-4">
                  <div>
                    <p className="font-mono text-sm text-amber-200">{a.operation}</p>
                    <p className="text-xs text-slate-400 mt-0.5">Demandée par <span className="text-slate-200">{a.key_name}</span> · {fmtDate(a.created_at)} · expire {fmtDate(a.expires_at)}</p>
                  </div>
                  <div className="flex gap-2 shrink-0">
                    <Button size="sm" variant="primary" loading={decide.isPending} onClick={() => decide.mutate({ token: a.token, approve: true })}><Check className="w-3.5 h-3.5" /> Approuver</Button>
                    <Button size="sm" variant="ghost" className="text-red-400" onClick={() => decide.mutate({ token: a.token, approve: false })}><X className="w-3.5 h-3.5" /> Refuser</Button>
                  </div>
                </div>
                <pre className="mt-3 text-[11px] font-mono text-slate-300 bg-slate-950/60 rounded-lg p-3 max-h-72 overflow-auto whitespace-pre-wrap">{JSON.stringify(a.summary, null, 2)}</pre>
              </div>
            ))}
          </div>
        )}
      </Card>
      <Card title="Décisions récentes" dot="bg-slate-500">
        {history.length === 0 ? <p className="text-sm text-slate-500">Aucune.</p> : (
          <table className="w-full text-xs">
            <thead><tr className="text-slate-400 border-b border-white/[0.04] uppercase tracking-wider text-[10px]">
              <th className="text-left py-2 px-2">Opération</th><th className="text-left py-2 px-2">Clé</th><th className="text-left py-2 px-2">État</th><th className="text-left py-2 px-2">Décision</th>
            </tr></thead>
            <tbody className="divide-y divide-white/[0.03]">
              {history.map((a: any) => (
                <tr key={a.token}>
                  <td className="py-1.5 px-2 font-mono text-blue-300">{a.operation}</td>
                  <td className="py-1.5 px-2 text-slate-300">{a.key_name}</td>
                  <td className="py-1.5 px-2 text-slate-400">{({ ready: 'approuvée, non utilisée', used: 'exécutée', rejected: 'refusée', expired: 'expirée' } as any)[a.status] ?? a.status}</td>
                  <td className="py-1.5 px-2 text-slate-500">{a.decided_by ? `${a.decided_by} · ${fmtDate(a.decided_at)}` : '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Card>
    </>
  )
}

// ─── AI clients ──────────────────────────────────────────────

type Client = 'claude-code' | 'claude-desktop' | 'codex' | 'gemini' | 'opencode' | 'generic'
const clients: { id: Client; label: string }[] = [
  { id: 'claude-code', label: 'Claude Code' },
  { id: 'claude-desktop', label: 'Claude Desktop' },
  { id: 'codex', label: 'Codex CLI' },
  { id: 'gemini', label: 'Gemini CLI' },
  { id: 'opencode', label: 'OpenCode' },
  { id: 'generic', label: 'Autre client MCP' },
]

export function ClientsPanel({ baseURL }: { baseURL: string }) {
  const [client, setClient] = useState<Client>('claude-code')
  const [exe, setExe] = useState('C:\\Program Files\\NetTools\\NetTools.exe')
  const mcp = `${baseURL}/mcp`
  const json = (v: unknown) => JSON.stringify(v, null, 2)
  const stdio = { command: exe, args: ['--mcp-stdio', '--url', baseURL], env: { NETTOOLS_API_KEY: '<CLE_API>' } }
  const cfg = useMemo(() => {
    switch (client) {
      case 'claude-code':
        return { title: 'Terminal (PowerShell ou bash)', note: 'Portée « user » : disponible dans tous vos projets. Vérification : claude mcp list.',
          code: `claude mcp add --transport http --scope user nettools ${mcp} --header "Authorization: Bearer <CLE_API>"` }
      case 'claude-desktop':
        return { title: 'claude_desktop_config.json (Paramètres › Développeur › Modifier la configuration)', note: 'Claude Desktop lance les serveurs locaux en stdio : NetTools.exe sert de passerelle vers le moteur.',
          code: json({ mcpServers: { nettools: stdio } }) }
      case 'codex':
        return { title: '~/.codex/config.toml', note: 'Définissez NETTOOLS_API_KEY dans l\'environnement de Codex (la clé n\'est pas écrite dans le fichier).',
          code: `[mcp_servers.nettools]\nurl = "${mcp}"\nbearer_token_env_var = "NETTOOLS_API_KEY"\n\n# Variante stdio :\n# [mcp_servers.nettools]\n# command = '${exe}'\n# args = ["--mcp-stdio", "--url", "${baseURL}"]\n# env = { NETTOOLS_API_KEY = "<CLE_API>" }` }
      case 'gemini':
        return { title: '~/.gemini/settings.json', note: 'httpUrl = transport HTTP « streamable ». Vérification : /mcp dans Gemini CLI.',
          code: json({ mcpServers: { nettools: { httpUrl: mcp, headers: { Authorization: 'Bearer <CLE_API>' } } } }) }
      case 'opencode':
        return { title: 'opencode.json (projet) ou ~/.config/opencode/opencode.json', note: '{env:NETTOOLS_API_KEY} est remplacé par la variable d\'environnement.',
          code: json({ $schema: 'https://opencode.ai/config.json', mcp: { nettools: { type: 'remote', url: mcp, enabled: true, headers: { Authorization: 'Bearer {env:NETTOOLS_API_KEY}' } } } }) }
      default:
        return { title: 'Configuration générique', note: 'Clients HTTP « streamable » : url + en-tête Authorization. Clients stdio uniquement : commande ci-dessous.',
          code: json({ mcpServers: { nettools: { type: 'http', url: mcp, headers: { Authorization: 'Bearer <CLE_API>' } }, 'nettools-stdio': stdio } }) }
    }
  }, [client, mcp, exe, baseURL])
  return (
    <>
      <Card title="Connecter un client IA" dot="bg-violet-500">
        <div className="flex flex-wrap gap-2 mb-5">
          {clients.map(c => (
            <button key={c.id} onClick={() => setClient(c.id)}
              className={cn('px-3 py-1.5 rounded-lg text-xs font-semibold border', client === c.id ? 'border-violet-500/50 bg-violet-500/10 text-violet-200' : 'border-white/[0.06] text-slate-400 hover:text-slate-200')}>
              {c.label}
            </button>
          ))}
        </div>
        {(client === 'claude-desktop' || client === 'codex' || client === 'generic') && (
          <div className="mb-4 max-w-xl"><Input label="Chemin de NetTools.exe (passerelle stdio)" value={exe} onChange={e => setExe(e.target.value)} /></div>
        )}
        <CodeBlock title={cfg.title} code={cfg.code} note={cfg.note} />
      </Card>
      <Card title="Bonnes pratiques" dot="bg-slate-500">
        <ul className="text-xs text-slate-400 space-y-2 list-disc pl-5">
          <li>Une clé par client IA, avec le profil le plus restreint possible (Lecture seule pour un assistant de diagnostic).</li>
          <li>Cochez « approbation requise » : l'agent prépare les modifications, vous les approuvez ici, requête par requête.</li>
          <li>Restreignez la clé à des groupes d'équipements si l'agent ne doit voir qu'un site.</li>
          <li>Les sorties d'équipements sont transmises comme données non fiables : l'agent est averti de ne suivre aucune instruction qu'elles contiennent.</li>
          <li>Ressources MCP (inventaire, groupes, tâches, documentation) et prompts (diagnostic, audit, sauvegarde, changement contrôlé) sont découverts automatiquement par le client.</li>
        </ul>
      </Card>
    </>
  )
}

// ─── Diagnostics ─────────────────────────────────────────────

export function DiagnosticsPanel() {
  const { toast } = useToast()
  const test = useMutation({ mutationFn: () => backend.RunEngineSelfTest() })
  const { data: hostKeys = [], refetch } = useQuery({ queryKey: ['ssh-host-keys'], queryFn: () => backend.GetSSHHostKeys(), refetchInterval: 10000 })
  const [confirmTrust, setConfirmTrust] = useState<string | null>(null)
  const trust = useMutation({
    mutationFn: (k: any) => backend.TrustSSHHostKey(k.endpoint, k.pending_fingerprint),
    onSuccess: () => { setConfirmTrust(null); refetch(); toast('Nouvelle clé approuvée', 'success') },
    onError: (e: any) => toast(String(e?.message || e), 'error'),
  })
  const forget = useMutation({
    mutationFn: (endpoint: string) => backend.ForgetSSHHostKey(endpoint),
    onSuccess: () => { refetch(); toast('Clé oubliée', 'success') },
    onError: (e: any) => toast(String(e?.message || e), 'error'),
  })
  const icon = (level: string) => level === 'ok' ? <CircleCheck className="w-4 h-4 text-emerald-400" /> : level === 'warning' ? <TriangleAlert className="w-4 h-4 text-amber-400" /> : <CircleAlert className="w-4 h-4 text-red-400" />
  return (
    <>
      <Card title="Autodiagnostic" dot="bg-emerald-500" actions={
        <Button size="sm" variant="primary" loading={test.isPending} onClick={() => test.mutate()}><Stethoscope className="w-3.5 h-3.5" /> Lancer</Button>
      }>
        {!test.data ? <p className="text-sm text-slate-500">Vérifie la base de données, le verrou moteur, le planificateur, l'API REST et le serveur MCP tels qu'un client les voit, ainsi que la politique de sécurité.</p> : (
          <div className="divide-y divide-white/[0.04]">
            {(test.data as any[]).map((c: any) => (
              <div key={c.name} className="flex items-start gap-3 py-2.5">
                {icon(c.level)}
                <div><p className="text-sm text-slate-200">{c.name}</p><p className="text-xs text-slate-500 font-mono break-all">{c.detail}</p></div>
              </div>
            ))}
          </div>
        )}
      </Card>
      <Card title={`Clés d'hôte SSH (${(hostKeys as any[]).length})`} dot="bg-indigo-500">
        <p className="text-xs text-slate-500 mb-4">NetTools mémorise la clé de chaque équipement à la première connexion. Si elle change (remplacement de matériel, réinstallation… ou interception), la connexion est refusée jusqu'à votre approbation : comparez l'empreinte avec celle affichée par l'équipement (<code>show crypto key mypubkey</code>, <code>display ssh server-info</code>…).</p>
        {(hostKeys as any[]).length === 0 ? <p className="text-sm text-slate-500">Aucune clé enregistrée.</p> : (
          <table className="w-full text-xs">
            <thead><tr className="text-slate-400 border-b border-white/[0.04] uppercase tracking-wider text-[10px]">
              <th className="text-left py-2 px-2">Équipement</th><th className="text-left py-2 px-2">Empreinte</th><th className="text-left py-2 px-2">État</th><th className="text-left py-2 px-2">Vue</th><th />
            </tr></thead>
            <tbody className="divide-y divide-white/[0.03]">
              {(hostKeys as any[]).map((k: any) => (
                <tr key={k.endpoint} className={cn(k.status !== 'trusted' && 'bg-amber-500/[0.04]')}>
                  <td className="py-2 px-2 font-mono text-slate-200">{k.endpoint}</td>
                  <td className="py-2 px-2 font-mono text-slate-400 break-all">
                    {k.fingerprint && <span className="block">{k.key_type} {k.fingerprint}</span>}
                    {k.pending_fingerprint && <span className="block text-amber-300">présentée : {k.pending_type} {k.pending_fingerprint}</span>}
                  </td>
                  <td className="py-2 px-2">
                    {k.status === 'trusted' ? <span className="inline-flex items-center gap-1 text-emerald-400"><ShieldCheck className="w-3.5 h-3.5" /> approuvée</span>
                      : <span className="inline-flex items-center gap-1 text-amber-300"><ShieldAlert className="w-3.5 h-3.5" /> {k.status === 'mismatch' ? 'clé différente' : 'à approuver'}</span>}
                  </td>
                  <td className="py-2 px-2 text-slate-500">{fmtDate(k.last_seen_at)}</td>
                  <td className="py-2 px-2 text-right whitespace-nowrap">
                    {k.pending_fingerprint && (confirmTrust === k.endpoint ? (
                      <span className="inline-flex gap-1">
                        <Button size="sm" variant="primary" loading={trust.isPending} onClick={() => trust.mutate(k)}>Empreinte vérifiée</Button>
                        <Button size="sm" variant="ghost" onClick={() => setConfirmTrust(null)}>Annuler</Button>
                      </span>
                    ) : <Button size="sm" variant="secondary" onClick={() => setConfirmTrust(k.endpoint)}>Approuver</Button>)}
                    <Button size="sm" variant="ghost" className="text-slate-500" title="Oublier" onClick={() => forget.mutate(k.endpoint)}><Trash2 className="w-3.5 h-3.5" /></Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Card>
    </>
  )
}
