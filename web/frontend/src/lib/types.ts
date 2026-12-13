export type DashboardLinks = Record<string, string>;

export interface User {
  id: number;
  username: string;
  role: 'viewer' | 'operator' | 'admin';
  disabled: boolean;
  totp_enabled: boolean;
  created_at: number;
}

export interface MeResponse {
  id: number;
  username: string;
  role: 'viewer' | 'operator' | 'admin';
  totp_enabled: boolean;
  server_version: string;
  server_started_at: string;
  links: DashboardLinks;
}

export interface FreezeState {
  enabled: boolean;
  reason: string;
  set_by: string;
  set_at: number;
}

export interface AppInfo {
  id: number;
  name: string;
  owner: string;
  repo: string;
  url: string;
  position?: number;
}

export interface FailureJob {
  name: string;
  conclusion: string;
  url: string;
}

export interface RunFailure {
  jobs: FailureJob[];
  failed_job?: string;
  message?: string;
  more?: number;
  error?: string;
  note?: string;
}

export interface RunView {
  id: number;
  workflow_id: number;
  workflow: string;
  name: string;
  display_title?: string;
  event: string;
  branch: string;
  head_branch?: string;
  status: string;
  conclusion: string;
  url: string;
  html_url?: string;
  created_at: string;
  updated_at: string;
  failure?: RunFailure;
}

export interface ButtonInput {
  name: string;
  value?: string;
  ask?: boolean;
  label?: string;
  pattern?: string;
}

export interface Button {
  id: number;
  app_id: number;
  label: string;
  workflow: string;
  ref: string;
  env_scope: '' | 'staging' | 'production';
  inputs: ButtonInput[];
  role: 'operator' | 'admin';
  strong_confirm: boolean;
  gated: boolean;
  position: number;
}

export interface Dispatch {
  id: number;
  button_id: number;
  app_id: number;
  username: string;
  request_id: string;
  ref: string;
  inputs: Record<string, string>;
  state: 'dispatched' | 'found' | 'not_found' | 'failed';
  run_id: number;
  run_url: string;
  error: string;
  created_at: number;
}

export interface DispatchView extends Dispatch {
  run?: RunView;
  run_error?: string;
}

export interface ButtonView extends Button {
  can_press: boolean;
  last?: DispatchView;
}

export interface ReleaseAsset {
  id: number;
  name: string;
  size: number;
  sha256: string;
}

export interface Release {
  tag: string;
  name: string;
  published_at: string;
  prerelease: boolean;
  url: string;
  notes: string;
  assets: ReleaseAsset[];
}

export interface EnvironmentView {
  name: string;
  version: string;
  commit?: string;
  short?: string;
  commit_url?: string;
  run_url: string;
  ran_at?: string;
  at?: string;
  behind?: number;
}

export interface AppCard extends AppInfo {
  default_branch: string;
  runs: RunView[];
  buttons: ButtonView[];
  error: string;
  release?: Release;
  release_error: string;
  environments: EnvironmentView[];
}

export interface AppsResponse {
  apps: AppCard[];
  freeze?: FreezeState;
  refresh_seconds: number;
}

export interface WorkflowItem {
  id: number;
  name: string;
  path: string;
}

export interface AppRunsResponse {
  app: AppInfo;
  workflows: WorkflowItem[];
  runs: RunView[];
  buttons: ButtonView[];
  can_control?: boolean;
  releases: Release[];
  releases_error: string;
  refresh_seconds: number;
}

export interface AppVersionsResponse {
  latest_release: string;
  environments: EnvironmentView[];
  unknown_deploys: number;
  releases_error: string;
}

export interface SecurityCell {
  state: 'ok' | 'none' | 'refused' | 'error';
  critical: number;
  high: number;
  medium: number;
  low: number;
  ignored: number;
  ignored_expiring_7d: number;
  scanned_at: string;
  target: string;
  commit: string;
  branch: string;
  stale: boolean;
  message: string;
}

export interface SecurityRow extends AppInfo {
  cells: Record<string, SecurityCell>;
}

export interface ComplianceCall {
  file: string;
  ref: string;
  tag: string;
  pinned: boolean;
  workflow: string;
  state: string;
  latest_tag: string;
}

export interface ComplianceRow extends AppInfo {
  error: string;
  flagged: boolean;
  flag: string;
  calls: ComplianceCall[];
}

export interface SecretItem {
  name: string;
  updated_at: string;
  old: boolean;
}

export interface SecretsRow extends AppInfo {
  state: 'ok' | 'error';
  message: string;
  total: number;
  secrets: SecretItem[];
}

export interface HistoryEvent {
  id: number;
  at: number;
  username: string;
  action: string;
  target: string;
  result: string;
  detail: string;
  ip: string;
}

export interface AccountView {
  id: number;
  login: string;
  created_at: number;
  token_set_at: number;
  token_set: boolean;
  auth_type: 'pat' | 'github_app';
  app_id: number;
  installation_id: number;
  webhook_secret_set: boolean;
  expires: string;
  expires_at: number;
  stats: {
    requests: number;
    not_modified: number;
    from_memory: number;
    rate_known: boolean;
    rate_limit: number;
    rate_remaining: number;
    rate_reset: number;
  };
}

export interface UserAppRole {
  id: number;
  user_id: number;
  username: string;
  app_id: number;
  app_name: string;
  env_scope: 'all' | 'staging' | 'production';
  role: 'viewer' | 'operator' | 'maintainer';
  created_at: number;
}

export interface RBACResponse {
  roles: UserAppRole[];
  scoped_users: number[];
  users: User[];
  apps: AppInfo[];
}

export interface SessionInfo {
  id: string;
  ip: string;
  user_agent: string;
  created_at: number;
  last_used_at: number;
  current: boolean;
}

export interface GithubAlert {
  login: string;
  expires: string;
  expires_at: number;
  expired: boolean;
}

export interface OpenBaoConfig {
  address: string;
  auth_mode: 'token' | 'approle';
  role_id: string;
  approle_mount: string;
  namespace: string;
  creds_set_at: number;
  creds_set: boolean;
  allow_protected: boolean;
}

export interface OpenBaoTargetDrift {
  id: number;
  mapping_id: number;
  app_id: number;
  app_name: string;
  owner: string;
  repo: string;
  last_synced_version: number;
  github_updated_at: string;
  pushed_at: number;
  synced_by: string;
  drift: 'synced' | 'openbao_newer' | 'changed_on_github' | 'missing' | 'error';
  message?: string;
}

export interface OpenBaoMappingView {
  id: number;
  mount: string;
  path: string;
  key: string;
  target_type: 'actions' | 'dependabot' | 'variable';
  target_name: string;
  protected: boolean;
  created_at: number;
  openbao_version: number;
  openbao_error?: string;
  targets: OpenBaoTargetDrift[];
}

export interface WorkflowStepIR {
  id?: string;
  name?: string;
  if?: string;
  uses?: string;
  with?: Record<string, string>;
  run?: string;
  shell?: string;
  working_directory?: string;
  env?: Record<string, string>;
}

export interface WorkflowJobIR {
  id: string;
  name?: string;
  kind: 'steps' | 'reusable_caller';
  needs?: string[];
  if?: string;
  runs_on?: string;
  permissions?: Record<string, string>;
  timeout_minutes?: number;
  env?: Record<string, string>;
  uses?: string;
  with?: Record<string, string>;
  secrets?: Record<string, string>;
  steps?: WorkflowStepIR[];
}

export interface WorkflowIR {
  schema_version: number;
  name: string;
  run_name?: string;
  button_ready?: boolean;
  permissions?: Record<string, string>;
  concurrency?: { group: string; cancel_in_progress: boolean };
  on: {
    push?: { branches?: string[] };
    pull_request?: { branches?: string[] };
    schedule?: Array<{ cron: string }>;
    workflow_dispatch?: { inputs?: Record<string, { description?: string; type: string; required?: boolean; default?: string; options?: string[] }> };
  };
  env?: Record<string, string>;
  jobs: WorkflowJobIR[];
  layout?: Record<string, { x: number; y: number }>;
}

export interface LintFinding {
  rule: string;
  severity: 'error' | 'warning';
  line: number;
  column: number;
  message: string;
}

export interface RepoReadiness {
  default_branch: string;
  branch_protection_enabled: boolean;
  required_reviewers: number;
  codeowners_present: boolean;
  codeowners_covers_workflows: boolean;
  warnings: string[];
  ready: boolean;
}

export interface DriftReport {
  expected_hash: string;
  actual_hash: string;
  header_found: boolean;
  drifted: boolean;
  diff: string;
}

export interface CompileResult {
  ir_hash: string;
  yaml: string;
  findings: LintFinding[];
}

export interface LegacyInspection {
  file: string;
  name: string;
  managed: boolean;
  ir_hash?: string;
  jobs_count: number;
  findings: LintFinding[];
  imported_ir?: WorkflowIR;
}

export interface DesignerWorkflowView {
  file: string;
  managed: boolean;
  ir_hash?: string;
  ir?: WorkflowIR;
  compiled?: CompileResult;
  drift?: DriftReport;
  inspection?: LegacyInspection;
  github_yaml?: string;
  updated_at?: number;
  updated_by?: string;
}

export interface TemplateParam {
  name: string;
  label: string;
  default: string;
  description?: string;
}

export interface TemplateSpec {
  slug: string;
  name: string;
  description: string;
  default_file: string;
  built_in: boolean;
  uses_pipelines_sha: boolean;
  params: TemplateParam[];
  ir_json: string;
}

export interface TemplatesListResponse {
  pipelines_tag: string;
  pipelines_sha: string;
  templates: TemplateSpec[];
}

export interface BulkPreviewItem {
  app_id: number;
  app_name: string;
  repo: string;
  file: string;
  ir_hash?: string;
  diff?: string;
  drifted: boolean;
  readiness: RepoReadiness;
  error?: string;
}

export interface BulkApplyResult {
  app_id: number;
  app_name: string;
  file: string;
  ok: boolean;
  message: string;
  pull_request?: {
    number: number;
    html_url: string;
    head_ref: string;
  };
}

export interface JobLogLine {
  number: number;
  text: string;
  error?: boolean;
}

export interface JobLogTail {
  job_id: number;
  job_name: string;
  conclusion: string;
  html_url?: string;
  truncated?: boolean;
  lines: JobLogLine[];
}

export interface InboxFailureItem extends RunView {
  app_id: number;
  app_name: string;
  owner: string;
  repo: string;
  can_rerun: boolean;
}

export interface MatrixDeployButton {
  id: number;
  label: string;
  env_scope: string;
  workflow: string;
  strong_confirm: boolean;
  can_press: boolean;
}

export interface MatrixAppRow {
  app_id: number;
  app_name: string;
  owner: string;
  repo: string;
  url: string;
  default_branch: string;
  latest_release: string;
  previous_version: string;
  ahead_of_prod?: number;
  compare_url?: string;
  environments: EnvironmentView[];
  deploy_buttons: MatrixDeployButton[];
  error?: string;
}

export interface ConfigImportResult {
  apps_upserted: number;
  buttons_upserted: number;
  roles_set: number;
  mappings_created: number;
  warnings?: string[];
}



