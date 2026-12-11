// Connection between the interface and the NetTools engine.
//
// In standalone mode the interface runs its own engine (Wails bindings call it
// directly). When an engine already runs (Windows service, --headless) the Go
// side switches to client mode: every binding is then routed to the engine
// through EngineCall, except the few methods that must run in the interface
// process (file dialogs, connection management).

export interface EngineConnection {
  mode: 'local' | 'remote'
  state: 'local' | 'connected' | 'needs_key' | 'unreachable'
  url: string
  holder?: { pid: number; mode: string; version: string; api_url?: string }
  engine_mode?: string
  engine_version?: string
  key_name?: string
  message?: string
  can_use_local: boolean
}

const LOCAL_ONLY = new Set([
  'EngineCall', 'ConnectEngine', 'GetEngineConnection', 'ForgetEngineConnection', 'UseLocalEngine',
  'OpenAPIDocs', 'ExportInventory', 'ImportInventoryJSON', 'ExportScan', 'ExportBackupsZip', 'ExportDiffHTML',
])

type Bindings = Record<string, (...args: unknown[]) => Promise<unknown>>

function bindings(): Bindings | undefined {
  return (window as any)?.go?.main?.App as Bindings | undefined
}

let routed = false

/** Routes the bindings to the remote engine (idempotent). */
export function routeToEngine() {
  const app = bindings()
  if (!app || routed) return
  const engineCall = app.EngineCall
  for (const name of Object.keys(app)) {
    if (LOCAL_ONLY.has(name)) continue
    app[name] = (...args: unknown[]) => engineCall(name, args)
  }
  routed = true
}

export async function getEngineConnection(): Promise<EngineConnection> {
  const app = bindings()
  if (!app?.GetEngineConnection) {
    return { mode: 'local', state: 'local', url: '', can_use_local: false }
  }
  return (await app.GetEngineConnection()) as EngineConnection
}

export async function connectEngine(url: string, key: string): Promise<EngineConnection> {
  return (await bindings()!.ConnectEngine(url, key)) as EngineConnection
}

export async function useLocalEngine(): Promise<EngineConnection> {
  return (await bindings()!.UseLocalEngine()) as EngineConnection
}

export async function forgetEngineConnection(): Promise<void> {
  await bindings()!.ForgetEngineConnection()
}
