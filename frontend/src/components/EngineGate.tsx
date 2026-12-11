import { useEffect, useState } from 'react'
import { Server, KeyRound, RefreshCw, MonitorSmartphone } from 'lucide-react'
import Button from './Button'
import Input from './Input'
import { EventsOn } from '../../wailsjs/runtime/runtime'
import {
  EngineConnection, connectEngine, getEngineConnection, routeToEngine, useLocalEngine,
} from '../lib/engine'

const holderLabel: Record<string, string> = {
  service: 'service Windows',
  headless: 'moteur sans interface (--headless)',
  desktop: 'autre fenêtre NetTools',
}

/**
 * EngineGate decides which engine the interface drives before rendering it:
 * its own (standalone) or the one already running (service, headless).
 */
export default function EngineGate({ children }: { children: React.ReactNode }) {
  const [conn, setConn] = useState<EngineConnection | null>(null)

  const refresh = async () => {
    const c = await getEngineConnection()
    if (c.mode === 'remote') routeToEngine()
    setConn(c)
  }

  useEffect(() => {
    void refresh()
    return EventsOn('engine:connection', (c: EngineConnection) => setConn(c))
  }, [])

  if (!conn) {
    return <div className="h-screen bg-[#030712]" />
  }
  // A transient loss keeps the interface mounted: the banner reports it and
  // the connection is retried automatically.
  const connectedOnce = conn.mode === 'local' || conn.state === 'connected' || (conn.state === 'unreachable' && !!conn.key_name)
  if (connectedOnce) {
    return (
      <>
        {conn.mode === 'remote' && conn.state === 'unreachable' && (
          <div className="fixed top-0 inset-x-0 z-50 bg-amber-500/15 border-b border-amber-500/30 text-amber-200 text-xs px-4 py-1.5 text-center">
            {conn.message || 'Moteur NetTools injoignable, nouvelle tentative…'}
          </div>
        )}
        {children}
      </>
    )
  }
  return <EngineConnect conn={conn} onConnected={setConn} />
}

function EngineConnect({ conn, onConnected }: { conn: EngineConnection; onConnected: (c: EngineConnection) => void }) {
  const [url, setUrl] = useState(conn.url || 'http://127.0.0.1:8742')
  const [key, setKey] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const submit = async () => {
    setBusy(true)
    setError('')
    try {
      const c = await connectEngine(url, key)
      routeToEngine()
      onConnected(c)
    } catch (e) {
      setError(String(e))
    } finally {
      setBusy(false)
    }
  }

  const local = async () => {
    setBusy(true)
    try {
      await useLocalEngine()
      window.location.reload()
    } catch (e) {
      setError(String(e))
      setBusy(false)
    }
  }

  const h = conn.holder
  return (
    <div className="h-screen bg-[#030712] text-slate-200 flex items-center justify-center p-6">
      <div className="w-full max-w-lg bg-slate-900/60 border border-white/[0.06] rounded-2xl p-8 space-y-6">
        <div className="flex items-start gap-4">
          <div className="p-3 rounded-xl bg-blue-500/10 border border-blue-500/20">
            <Server className="w-6 h-6 text-blue-400" />
          </div>
          <div>
            <h1 className="text-lg font-semibold text-white">Un moteur NetTools est déjà en service</h1>
            <p className="text-sm text-slate-400 mt-1">
              {h?.mode ? `Il fonctionne en ${holderLabel[h.mode] ?? h.mode}${h.pid ? ` (PID ${h.pid})` : ''}. ` : ''}
              L'interface va le piloter au lieu de démarrer un second moteur : les tâches planifiées ne s'exécutent ainsi
              qu'une seule fois.
            </p>
          </div>
        </div>

        {conn.message && <p className="text-xs text-amber-300 bg-amber-500/10 border border-amber-500/20 rounded-lg px-3 py-2">{conn.message}</p>}

        <div className="space-y-4">
          <Input label="Adresse du moteur" value={url} onChange={e => setUrl(e.target.value)} placeholder="http://127.0.0.1:8742" />
          <Input label="Clé API (profil Administrateur)" type="password" value={key} onChange={e => setKey(e.target.value)}
            placeholder="ntk_…" icon={<KeyRound className="w-4 h-4" />} autoComplete="off" />
          <p className="text-xs text-slate-500">
            La clé d'administration est affichée une seule fois à l'installation du service
            (<code className="text-slate-400">NetTools.exe --service install</code>). Elle est ensuite conservée chiffrée
            pour votre session Windows.
          </p>
          {error && <p className="text-xs text-red-400">{error}</p>}
        </div>

        <div className="flex flex-wrap gap-3 justify-between">
          <div className="flex gap-2">
            <Button variant="primary" loading={busy} disabled={!key.trim() || !url.trim()} onClick={submit}>Se connecter</Button>
            <Button variant="ghost" onClick={() => window.location.reload()}><RefreshCw className="w-4 h-4" /> Réessayer</Button>
          </div>
          {conn.can_use_local && (
            <Button variant="outline" onClick={local} disabled={busy}><MonitorSmartphone className="w-4 h-4" /> Moteur local</Button>
          )}
        </div>
      </div>
    </div>
  )
}
