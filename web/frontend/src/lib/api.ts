export interface ApiResult<T> {
  ok: boolean;
  status: number;
  data: T;
  error?: string;
}

export async function api<T = Record<string, unknown>>(
  method: string,
  path: string,
  body?: unknown,
): Promise<ApiResult<T>> {
  const init: RequestInit = { method, credentials: 'same-origin' };
  if (body !== undefined) {
    init.headers = { 'Content-Type': 'application/json' };
    init.body = JSON.stringify(body);
  }
  const resp = await fetch(path, init);
  let data: unknown = {};
  const text = await resp.text();
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { error: text };
    }
  }
  const errObj = data as { error?: string };
  return {
    ok: resp.ok,
    status: resp.status,
    data: data as T,
    error: !resp.ok ? errObj.error || `HTTP ${resp.status}` : undefined,
  };
}

export function safeGitHubUrl(raw: string | undefined | null): string {
  if (!raw) return '';
  return raw.startsWith('https://github.com/') ? raw : '';
}

export function safeDashboardUrl(raw: string | undefined | null): string {
  if (!raw) return '';
  return /^https:\/\/[^\s]+$/.test(raw) ? raw : '';
}

export function formatUnix(unixSec: number): string {
  if (!unixSec) return '—';
  return new Date(unixSec * 1000).toLocaleString();
}

export function formatIso(iso: string | undefined | null): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString();
}

export function formatUptime(startedIso: string): string {
  if (!startedIso) return '';
  const ms = Date.parse(startedIso);
  if (Number.isNaN(ms)) return '';
  const sec = Math.max(0, Math.floor((Date.now() - ms) / 1000));
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  if (d > 0) return `up ${d}d ${h}h`;
  if (h > 0) return `up ${h}h ${m}m`;
  return `up ${m}m`;
}

export function runDotClass(status: string, conclusion: string): string {
  if (status !== 'completed') return 'warn';
  if (conclusion === 'success') return '';
  if (conclusion === 'cancelled' || conclusion === 'skipped' || conclusion === 'neutral') return 'off';
  return 'bad';
}

export const ACTION_LABELS: Record<string, string> = {
  'login': 'Login',
  'logout': 'Logout',
  'totp.enable': 'Set up authenticator',
  'totp.reset': 'Reset own authenticator',
  'unauthenticated': 'Request without a login',
  'view': 'View',
  'users.manage': 'Manage users',
  'github.manage': 'Manage GitHub accounts and apps',
  'github.account.add': 'Add GitHub account',
  'github.account.remove': 'Remove GitHub account',
  'github.token.set': 'Set GitHub token',
  'github.app.set': 'Configure GitHub App',
  'github.webhook.set': 'Set webhook secret',
  'github.token.test': 'Test GitHub credentials',
  'webhook.refused': 'Rejected GitHub webhook',
  'app.add': 'Add app',
  'app.change': 'Change app',
  'app.manage': 'Manage app',
  'app.remove': 'Remove app',
  'button.add': 'Add button',
  'button.change': 'Change button',
  'button.remove': 'Remove button',
  'button.press': 'Press button',
  'button.run': 'Run of a button press',
  'button.gate.refused': 'Deployment guard refused press',
  'button.gate.override': 'Override deployment guard',
  'release.download': 'Download release file',
  'user.create': 'Create user',
  'user.role': 'Change role',
  'user.password.reset': 'Reset password',
  'user.totp.reset': 'Reset authenticator',
  'user.disable': 'Disable user',
  'user.enable': 'Enable user',
  'password.change': 'Change own password',
  'sessions.revoke_others': 'Sign out other sessions',
  'settings.links': 'Other dashboards changed',
  'settings.freeze': 'Global Deployment Freeze changed',
  'rbac.role.set': 'Scoped RBAC role granted',
  'rbac.role.remove': 'Scoped RBAC role removed',
  'rbac.user.global': 'User restored to global RBAC',
  'openbao.config': 'OpenBao settings saved',
  'openbao.test': 'OpenBao connection tested',
  'openbao.mapping.add': 'OpenBao secret mapping added',
  'openbao.mapping.remove': 'OpenBao secret mapping removed',
  'openbao.sync': 'Synced OpenBao secret/variable to GitHub',
  'workflow.ir.save': 'Saved workflow IR draft',
  'workflow.pr.open': 'Opened workflow pull request',
  'workflow.pr.guardrail_override': 'Confirmed PR with Repo Readiness warnings',
  'workflow.guardrails.pr': 'Opened CODEOWNERS guardrails PR',
  'workflow.template.save': 'Saved workflow template',
  'workflow.template.remove': 'Removed workflow template',
  'workflow.bulk_pr': 'Bulk applied workflow PRs',
  'webhook.pr.validate': 'Validated workflow PR Check Run',
  'run.cancel': 'Canceled workflow run',
  'run.rerun_failed': 'Re-ran failed workflow jobs',
  'deploy.rollback': 'Triggered quick rollback',
  'config.import': 'Imported workflow-node.yaml configuration',
};
