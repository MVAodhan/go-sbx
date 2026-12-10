import { useEffect, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { SandboxService } from '../bindings/go-sbx'
import type { CreateRequest, DashboardState, SandboxDetail } from '../bindings/go-sbx'
import type { Inspect } from '../bindings/go-sbx/internal/sbx/models'
import type { Operation } from '../bindings/go-sbx/internal/store/models'
import { OperationUpdated, SandboxesChanged } from '../bindings/events'

type Tab = 'sandboxes' | 'activity'

// Default agent pre-selected in the create dialog.
const DEFAULT_AGENT = 'opencode'

function stateClass(state: string): string {
  switch (state) {
    case 'running':
      return 'badge badge-running'
    case 'stopped':
      return 'badge badge-stopped'
    case 'missing':
      return 'badge badge-missing'
    default:
      return 'badge badge-neutral'
  }
}

function opStatusClass(status: string): string {
  switch (status) {
    case 'succeeded':
      return 'badge badge-succeeded'
    case 'failed':
      return 'badge badge-failed'
    default:
      return 'badge badge-neutral'
  }
}

// countOf decodes the raw-JSON mount/server lists from inspect and reports
// their length; element shapes vary by configuration, so anything unexpected
// degrades to null rather than throwing.
function countOf(raw: unknown): number | null {
  try {
    const value = typeof raw === 'string' ? JSON.parse(raw) : raw
    return Array.isArray(value) ? value.length : null
  } catch {
    return null
  }
}

function formatTime(value: string): string {
  if (!value) return '—'
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? value : d.toLocaleString()
}

function suggestName(agent: string): string {
  return `${agent}-${Date.now().toString(36)}`
}

function DetailBody({ inspect }: { inspect: Inspect }) {
  const hostMounts = countOf(inspect.host_mounts)
  const runtimeMounts = countOf(inspect.runtime_mounts)
  const mcpServers = countOf(inspect.mcp_servers)
  return (
    <dl className="detail-grid">
      <dt>ID</dt>
      <dd className="mono">{inspect.id}</dd>
      <dt>State</dt>
      <dd>
        <span className={stateClass(inspect.state)}>{inspect.state}</span>
        {inspect.uptime && <span className="muted"> up {inspect.uptime}</span>}
      </dd>
      <dt>Agent</dt>
      <dd>{inspect.agent}</dd>
      <dt>Kits</dt>
      <dd className="mono">{inspect.kits?.length ? inspect.kits.join('\n') : '—'}</dd>
      <dt>Image</dt>
      <dd className="mono">{inspect.image || '—'}</dd>
      <dt>Network policy</dt>
      <dd>{inspect.network_policy?.scope || '—'}</dd>
      <dt>Sessions</dt>
      <dd>{inspect.sessions}</dd>
      <dt>Secrets</dt>
      <dd>{inspect.secrets?.map((s) => s.name).join(', ') || 'none'}</dd>
      <dt>Host mounts</dt>
      <dd>{hostMounts ?? '—'}</dd>
      <dt>Runtime mounts</dt>
      <dd>{runtimeMounts ?? '—'}</dd>
      <dt>MCP servers</dt>
      <dd>
        {mcpServers ?? '—'}
        {inspect.mcp_mode ? ` (${inspect.mcp_mode})` : ''}
      </dd>
      <dt>Created</dt>
      <dd>{formatTime(inspect.created_at)}</dd>
      <dt>Working dir</dt>
      <dd className="mono">{inspect.effective_working_dir || '—'}</dd>
    </dl>
  )
}

function App() {
  const [state, setState] = useState<DashboardState | null>(null)
  const [loadError, setLoadError] = useState('')
  const [selected, setSelected] = useState('')
  const [detail, setDetail] = useState<SandboxDetail | null>(null)
  const [detailLoading, setDetailLoading] = useState(false)
  const [detailError, setDetailError] = useState('')
  const [terminalNotice, setTerminalNotice] = useState('')
  const [copied, setCopied] = useState(false)

  const [ops, setOps] = useState<Operation[]>([])
  const [agents, setAgents] = useState<string[]>([])
  const [startDir, setStartDir] = useState('')
  const [startDirNote, setStartDirNote] = useState('')

  const [tab, setTab] = useState<Tab>('sandboxes')
  const [showRemoved, setShowRemoved] = useState(false)
  const [query, setQuery] = useState('')
  const [stateFilter, setStateFilter] = useState('')
  const [agentFilter, setAgentFilter] = useState('')
  const [opFilter, setOpFilter] = useState('')

  const [showCreate, setShowCreate] = useState(false)
  const [cName, setCName] = useState('')
  const [cAgent, setCAgent] = useState(DEFAULT_AGENT)
  const [cWorkspace, setCWorkspace] = useState('')
  const [createErr, setCreateErr] = useState('')
  const [createBusy, setCreateBusy] = useState(false)

  const [confirmRemove, setConfirmRemove] = useState<string | null>(null)
  const [removeInput, setRemoveInput] = useState('')

  const [showNewDir, setShowNewDir] = useState(false)
  const [ndParent, setNdParent] = useState('')
  const [ndName, setNdName] = useState('')
  const [ndErr, setNdErr] = useState('')

  const [editName, setEditName] = useState('')
  const [editTags, setEditTags] = useState('')
  const [editNotes, setEditNotes] = useState('')
  const [editPinned, setEditPinned] = useState(false)
  const [savingMeta, setSavingMeta] = useState(false)
  const [savedMsg, setSavedMsg] = useState('')

  const load = () => {
    SandboxService.Dashboard()
      .then((s) => {
        setState(s)
        setLoadError('')
      })
      .catch((err) => setLoadError(String(err)))
  }

  const loadOps = () => {
    SandboxService.RecentOperations(20)
      .then((list) => setOps(list ?? []))
      .catch(console.error)
  }

  const upsertOp = (op: Operation) => {
    setOps((prev) =>
      prev.some((o) => o.id === op.id) ? prev.map((o) => (o.id === op.id ? op : o)) : [op, ...prev],
    )
  }

  useEffect(() => {
    load()
    loadOps()
    SandboxService.Agents()
      .then((list) => setAgents(list ?? []))
      .catch(console.error)
    SandboxService.StartDirInfo()
      .then((info) => {
        setStartDir(info?.path ?? '')
        setStartDirNote(info?.note ?? '')
      })
      .catch(() => { })
    // The reconcile loop pushes full state snapshots when anything changes.
    Events.On(SandboxesChanged, (event) => {
      const payload = (event as { data?: DashboardState }).data
      if (payload) setState(payload)
    })
    Events.On(OperationUpdated, (event) => {
      const op = (event as { data?: Operation }).data
      if (op) upsertOp(op)
    })
  }, [])

  const openDetail = (name: string) => {
    setSelected(name)
    setDetail(null)
    setDetailError('')
    setTerminalNotice('')
    setSavedMsg('')
    setDetailLoading(true)
    SandboxService.GetSandbox(name)
      .then((d) => {
        setDetail(d)
        setEditName(d.view.displayName)
        setEditTags(d.view.tags)
        setEditNotes(d.view.notes)
        setEditPinned(d.view.pinned)
      })
      .catch((err) => setDetailError(String(err)))
      .finally(() => setDetailLoading(false))
  }

  const closeDetail = () => {
    setSelected('')
    setDetail(null)
    setDetailError('')
  }

  const saveMetadata = () => {
    setSavingMeta(true)
    setSavedMsg('')
    SandboxService.UpdateSandboxMetadata(selected, editName, editNotes, editTags, editPinned)
      .then(() => setSavedMsg('Saved'))
      .catch((err) => setDetailError(String(err)))
      .finally(() => setSavingMeta(false))
  }

  const openCreateModal = () => {
    setCAgent(DEFAULT_AGENT)
    setCName(suggestName(DEFAULT_AGENT))
    setCWorkspace(startDir)
    setCreateErr('')
    setShowCreate(true)
  }

  const submitCreate = () => {
    const req: CreateRequest = {
      name: cName.trim(),
      agent: cAgent,
      workspace: cWorkspace.trim(),
    }
    setCreateBusy(true)
    setCreateErr('')
    SandboxService.CreateSandbox(req)
      .then(() => {
        setShowCreate(false)
        loadOps()
      })
      .catch((err) => setCreateErr(String(err)))
      .finally(() => setCreateBusy(false))
  }

  const browse = () => {
    SandboxService.PickDirectory()
      .then((path) => {
        if (path) setCWorkspace(path)
      })
      .catch((err) => setCreateErr(String(err)))
  }

  const openNewDir = () => {
    setNdParent(cWorkspace.trim() || startDir)
    setNdName('')
    setNdErr('')
    setShowNewDir(true)
  }

  const browseParent = () => {
    SandboxService.PickDirectory()
      .then((path) => {
        if (path) setNdParent(path)
      })
      .catch((err) => setNdErr(String(err)))
  }

  const createDir = () => {
    SandboxService.CreateWorkspaceDir(ndParent.trim(), ndName.trim())
      .then((path) => {
        setCWorkspace(path)
        setShowNewDir(false)
      })
      .catch((err) => setNdErr(String(err)))
  }

  const openTerminal = (name: string) => {
    setTerminalNotice('')
    SandboxService.OpenTerminal(name).catch((err) =>
      setTerminalNotice(`Could not open Terminal: ${err}. Command: sbx run --name ${name}`),
    )
  }

  const copyCommand = (name: string) => {
    navigator.clipboard
      .writeText(`sbx run --name ${name}`)
      .then(() => {
        setCopied(true)
        setTimeout(() => setCopied(false), 2000)
      })
      .catch(() => setTerminalNotice(`Clipboard unavailable — run manually: sbx run --name ${name}`))
  }

  const startSandbox = (name: string) => {
    setDetailError('')
    SandboxService.StartSandbox(name).catch((err) => setDetailError(String(err)))
  }

  const stopSandbox = (name: string) => {
    setDetailError('')
    SandboxService.StopSandbox(name).catch((err) => setDetailError(String(err)))
  }

  const requestRemove = (name: string) => {
    setRemoveInput('')
    setConfirmRemove(name)
  }

  const confirmRemoveNow = () => {
    if (!confirmRemove || removeInput !== confirmRemove) return
    const name = confirmRemove
    SandboxService.RemoveSandbox(name)
      .then(() => {
        setConfirmRemove(null)
        closeDetail()
      })
      .catch((err) => {
        setConfirmRemove(null)
        setDetailError(String(err))
      })
  }

  const clearFilters = () => {
    setQuery('')
    setStateFilter('')
    setAgentFilter('')
  }

  const health = state?.health
  const unhealthy = !health || !!health.problem || !health.runtime_up || !health.logged_in
  const sandboxes = state?.sandboxes ?? []
  const visibleSandboxes = sandboxes.filter((sb) => showRemoved || !sb.missing)
  const runningOps = ops.filter((o) => o.status === 'running')
  const distinctAgents = [...new Set(sandboxes.map((sb) => sb.agent).filter(Boolean))].sort()
  const q = query.trim().toLowerCase()
  const filtered = visibleSandboxes.filter((sb) => {
    const matchesQuery =
      !q ||
      [sb.name, sb.displayName, sb.notes, sb.tags].some((v) => v.toLowerCase().includes(q))
    const matchesState = !stateFilter || sb.state === stateFilter
    const matchesAgent = !agentFilter || sb.agent === agentFilter
    return matchesQuery && matchesState && matchesAgent
  })
  const opNames = [...new Set(ops.map((o) => o.sandboxName))].sort()
  const shownOps = opFilter ? ops.filter((o) => o.sandboxName === opFilter) : ops

  return (
    <main className="container">
      <header className="topbar">
        <div>
          <h1 className="title">go-sbx</h1>
          <p className="subtitle">Local Docker Sandboxes</p>
        </div>
        <div className="topbar-actions">
          <button className="btn" onClick={openCreateModal}>
            New sandbox
          </button>
          <button className="btn btn-ghost" onClick={load}>
            Refresh
          </button>
        </div>
      </header>

      {(unhealthy || state?.liveError || loadError) && (
        <div className="banner" role="alert">
          <strong>Environment not ready</strong>
          <p>{loadError || state?.liveError || health?.problem}</p>
          <button className="btn btn-small" onClick={load}>
            Retry
          </button>
        </div>
      )}

      {runningOps.length > 0 && (
        <div className="banner banner-info">
          In progress: {runningOps.map((o) => `${o.op} ${o.sandboxName}`).join(', ')}…
        </div>
      )}

      <div className="view-bar">
        <nav className="tabs">
          <button
            className={tab === 'sandboxes' ? 'tab tab-active' : 'tab'}
            onClick={() => setTab('sandboxes')}
          >
            Sandboxes{state ? ` (${filtered.length})` : ''}
          </button>
          <button
            className={tab === 'activity' ? 'tab tab-active' : 'tab'}
            onClick={() => setTab('activity')}
          >
            Activity{ops.length ? ` (${ops.length})` : ''}
          </button>
        </nav>
        {state && sandboxes.length > 0 && (
          <label className="toggle">
            <input
              type="checkbox"
              checked={showRemoved}
              onChange={(e) => setShowRemoved(e.target.checked)}
            />
            <span className="switch" aria-hidden="true" />
            Show removed
          </label>
        )}
      </div>

      {tab === 'sandboxes' && (
        <>
          {!state && !loadError && <p className="muted">Loading…</p>}

          {state && visibleSandboxes.length === 0 && (
            <section className="card empty">
              <h2>{sandboxes.length === 0 ? 'No sandboxes yet' : 'No active sandboxes'}</h2>
              <p>
                {sandboxes.length === 0 ? (
                  <>
                    Use <strong>New sandbox</strong> above, or create one from a terminal —{' '}
                    <code>sbx create shell --name my-sandbox</code> — and it will appear here
                    within a few seconds.
                  </>
                ) : (
                  <>
                    All known sandboxes have been removed. Use the <strong>Show removed</strong>{' '}
                    switch above to see them.
                  </>
                )}
              </p>
            </section>
          )}

          {state && visibleSandboxes.length > 0 && (
            <div className="toolbar">
              <input
                className="search"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="Search name, notes, tags…"
                spellCheck={false}
              />
              <select value={stateFilter} onChange={(e) => setStateFilter(e.target.value)}>
                <option value="">All states</option>
                <option value="running">running</option>
                <option value="stopped">stopped</option>
                <option value="missing">missing</option>
              </select>
              <select value={agentFilter} onChange={(e) => setAgentFilter(e.target.value)}>
                <option value="">All agents</option>
                {distinctAgents.map((a) => (
                  <option key={a} value={a}>
                    {a}
                  </option>
                ))}
              </select>
            </div>
          )}

          {state && visibleSandboxes.length > 0 && filtered.length === 0 && (
            <section className="card empty">
              <h2>No matches</h2>
              <p>No sandboxes match the current search and filters.</p>
              <button className="btn btn-small" onClick={clearFilters}>
                Clear filters
              </button>
            </section>
          )}

          {filtered.length > 0 && (
            <table className="sandbox-table">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Agent</th>
                  <th>State</th>
                  <th>Workspace</th>
                  <th>Last seen</th>
                </tr>
              </thead>
              <tbody>
                {filtered.map((sb) => (
                  <tr
                    key={sb.name}
                    className={
                      sb.missing ? 'row-missing' : selected === sb.name ? 'row-selected' : ''
                    }
                    onClick={() => openDetail(sb.name)}
                  >
                    <td>
                      {sb.pinned && <span title="pinned">📌 </span>}
                      {sb.displayName || sb.name}
                      {sb.displayName && <span className="muted mono"> · {sb.name}</span>}
                    </td>
                    <td>{sb.agent}</td>
                    <td>
                      <span className={stateClass(sb.state)}>{sb.state}</span>
                    </td>
                    <td className="muted">{sb.workspace || '—'}</td>
                    <td className="muted">{formatTime(sb.lastSeenAt)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}

          {selected && (
            <section className="card detail">
              <div className="detail-head">
                <h2>{detail?.view.displayName || selected}</h2>
                <button className="btn btn-small" onClick={closeDetail}>
                  Close
                </button>
              </div>
              <div className="detail-actions">
                {detail && !detail.view.missing && (
                  <>
                    {detail.view.state === 'stopped' && (
                      <button className="btn btn-small" onClick={() => startSandbox(selected)}>
                        Start
                      </button>
                    )}
                    {detail.view.state === 'running' && (
                      <button
                        className="btn btn-small btn-ghost"
                        onClick={() => stopSandbox(selected)}
                      >
                        Stop
                      </button>
                    )}
                    <button className="btn btn-small" onClick={() => openTerminal(selected)}>
                      Open terminal
                    </button>
                    <button
                      className="btn btn-small btn-ghost"
                      onClick={() => copyCommand(selected)}
                    >
                      Copy attach command
                    </button>
                    {copied && <span className="muted">copied!</span>}
                    <button
                      className="btn btn-small btn-danger"
                      onClick={() => requestRemove(selected)}
                    >
                      Remove…
                    </button>
                  </>
                )}
                {terminalNotice && <span className="muted">{terminalNotice}</span>}
              </div>
              {detailLoading && <p className="muted">Inspecting…</p>}
              {detailError && <p className="error">{detailError}</p>}
              {detail?.inspect && <DetailBody inspect={detail.inspect} />}
              {detail && !detail.inspect && detail.detailError && (
                <p className="muted">Live inspect unavailable: {detail.detailError}</p>
              )}
              {detail && (
                <div className="edit-form">
                  <h3>Edit metadata</h3>
                  <label className="field">
                    Display name
                    <input
                      value={editName}
                      onChange={(e) => setEditName(e.target.value)}
                      placeholder={selected}
                      spellCheck={false}
                    />
                  </label>
                  <label className="field">
                    Tags <span className="muted">(comma-separated)</span>
                    <input
                      value={editTags}
                      onChange={(e) => setEditTags(e.target.value)}
                      placeholder="work, experiment"
                      spellCheck={false}
                    />
                  </label>
                  <label className="field">
                    Notes
                    <textarea
                      rows={3}
                      value={editNotes}
                      onChange={(e) => setEditNotes(e.target.value)}
                      placeholder="Free-form notes about this sandbox…"
                    />
                  </label>
                  <label className="toggle">
                    <input
                      type="checkbox"
                      checked={editPinned}
                      onChange={(e) => setEditPinned(e.target.checked)}
                    />
                    <span className="switch" aria-hidden="true" />
                    Pinned
                  </label>
                  <div className="modal-actions">
                    {savedMsg && <span className="muted">{savedMsg}</span>}
                    <button
                      className="btn btn-small"
                      onClick={saveMetadata}
                      disabled={savingMeta}
                    >
                      {savingMeta ? 'Saving…' : 'Save'}
                    </button>
                  </div>
                </div>
              )}
            </section>
          )}
        </>
      )}

      {tab === 'activity' && (
        <>
          <div className="toolbar">
            <select value={opFilter} onChange={(e) => setOpFilter(e.target.value)}>
              <option value="">All sandboxes</option>
              {opNames.map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
          </div>
          <section className="card feed">
            {shownOps.length === 0 ? (
              <p className="muted">No operations yet.</p>
            ) : (
              <ul>
                {shownOps.map((op) => (
                  <li key={op.id}>
                    <span className={opStatusClass(op.status)}>{op.status}</span>{' '}
                    <strong>{op.op}</strong> <span className="mono">{op.sandboxName}</span>{' '}
                    <span className="muted">· {formatTime(op.finishedAt || op.startedAt)}</span>
                    {op.detail && <div className="feed-detail muted">{op.detail}</div>}
                  </li>
                ))}
              </ul>
            )}
          </section>
        </>
      )}

      <footer className="footer">
        <span className="muted">
          {health?.sbx_version ? `sbx ${health.sbx_version}` : 'sbx: unknown'}
        </span>
        <span className="muted">
          {state ? `fetched ${formatTime(state.fetchedAt)} · polling every 5s` : ''}
        </span>
      </footer>

      {showCreate && (
        <div className="modal-overlay" onClick={() => !createBusy && setShowCreate(false)}>
          <div className="modal card" onClick={(e) => e.stopPropagation()}>
            <h2>New sandbox</h2>
            <label className="field">
              Name
              <input
                value={cName}
                onChange={(e) => setCName(e.target.value)}
                placeholder="my-sandbox"
                autoFocus
                spellCheck={false}
              />
            </label>
            <label className="field">
              Agent
              <select value={cAgent} onChange={(e) => setCAgent(e.target.value)}>
                {(agents.length ? agents : [DEFAULT_AGENT]).map((a) => (
                  <option key={a} value={a}>
                    {a}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              Workspace <span className="muted">(optional — empty means no host mount)</span>
              <div className="row">
                <input
                  value={cWorkspace}
                  onChange={(e) => setCWorkspace(e.target.value)}
                  placeholder="/path/to/project"
                  spellCheck={false}
                />
                <button className="btn btn-small" onClick={browse} type="button">
                  Browse…
                </button>
                <button className="btn btn-small btn-ghost" onClick={openNewDir} type="button">
                  New folder…
                </button>
              </div>
            </label>
            {startDirNote ? (
              <p className="muted hint">{startDirNote}</p>
            ) : startDir ? (
              <p className="muted hint">Workspace defaults to $GOSBX_STARTDIR.</p>
            ) : null}
            {createErr && <p className="error">{createErr}</p>}
            <p className="muted hint">
              On success a Terminal window opens attached to the sandbox (
              <code>sbx run --name …</code>). Creation can take a minute or two on first pull.
            </p>
            <div className="modal-actions">
              <button
                className="btn btn-ghost"
                onClick={() => setShowCreate(false)}
                disabled={createBusy}
              >
                Cancel
              </button>
              <button
                className="btn"
                onClick={submitCreate}
                disabled={createBusy || !cName.trim()}
              >
                {createBusy ? 'Starting…' : 'Create'}
              </button>
            </div>
          </div>
        </div>
      )}

      {showNewDir && (
        <div className="modal-overlay" onClick={() => setShowNewDir(false)}>
          <div className="modal card" onClick={(e) => e.stopPropagation()}>
            <h2>New workspace folder</h2>
            <label className="field">
              Parent directory
              <div className="row">
                <input
                  value={ndParent}
                  onChange={(e) => setNdParent(e.target.value)}
                  spellCheck={false}
                />
                <button className="btn btn-small" onClick={browseParent} type="button">
                  Browse…
                </button>
              </div>
            </label>
            <label className="field">
              Folder name
              <input
                value={ndName}
                onChange={(e) => setNdName(e.target.value)}
                placeholder="my-project"
                autoFocus
                spellCheck={false}
              />
            </label>
            <p className="muted hint mono">
              {ndParent.trim() && ndName.trim()
                ? `${ndParent.replace(/\/+$/, '')}/${ndName.trim()}`
                : '—'}
            </p>
            {ndErr && <p className="error">{ndErr}</p>}
            <div className="modal-actions">
              <button className="btn btn-ghost" onClick={() => setShowNewDir(false)}>
                Cancel
              </button>
              <button
                className="btn"
                disabled={!ndName.trim() || !ndParent.trim()}
                onClick={createDir}
              >
                Create &amp; use
              </button>
            </div>
          </div>
        </div>
      )}

      {confirmRemove && (
        <div className="modal-overlay">
          <div className="modal card">
            <h2>Remove sandbox</h2>
            <p>
              This permanently deletes <strong className="mono">{confirmRemove}</strong> and its
              state. This cannot be undone.
            </p>
            <label className="field">
              Type the name to confirm
              <input
                value={removeInput}
                onChange={(e) => setRemoveInput(e.target.value)}
                placeholder={confirmRemove}
                autoFocus
                spellCheck={false}
              />
            </label>
            <div className="modal-actions">
              <button className="btn btn-ghost" onClick={() => setConfirmRemove(null)}>
                Cancel
              </button>
              <button
                className="btn btn-danger"
                disabled={removeInput !== confirmRemove}
                onClick={confirmRemoveNow}
              >
                Remove
              </button>
            </div>
          </div>
        </div>
      )}
    </main>
  )
}

export default App
