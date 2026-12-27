export interface Profile {
  id: string;
  provider_account_id: string;
  harness_type: string;
  repository?: string;
  model?: string;
}

export interface Job {
  id: string;
  name: string;
  state: string;
  enabled: boolean;
  execution_profile_id: string;
  provider_account_id?: string;
  harness_type?: string;
  dispatch_tier: string;
  type: string;
  priority: number;
}

export interface Run {
  id: string;
  task_id: string;
  provider_account_id: string;
  state: string;
  started_at: string;
  completed_at?: string;
  summary?: string;
  outcome?: string;
  error?: string;
  warnings?: string[];
  artifacts?: { type: string; label: string; url?: string; path?: string }[];
}

export interface UsageWindow {
  remaining: number;
  resets_at: string;
  period_seconds?: number;
}

export interface Provider {
  id: string;
  label?: string;
  provider: string;
  paused: boolean;
  account_status: string;
  snapshot_stale: boolean;
  run_login_unknown?: string;
  error?: string;
  active_runs: number;
  latest_decision_at?: string;
  latest_decision?: { decision: string; reason: string };
  snapshot?: {
    observed_at: string;
    short?: UsageWindow;
    weekly: UsageWindow;
    weekly_unavailable?: boolean;
    short_window_unavailable?: boolean;
    short_window_not_started?: boolean;
    credits?: {
      promo_remaining: number;
      paid_available: number;
      expires_at?: string;
    };
  };
}

export interface Dashboard {
  generated_at: string;
  providers: Provider[];
  scheduler: { enabled: boolean; running: boolean };
  demo?: { scenario: string; synthetic: boolean };
}

export interface SearchDashboard extends Dashboard {
  tasks: Job[];
}

export interface NewJob {
  name?: string;
  prompt: string;
  profile: string;
  tier?: string;
  draft?: boolean;
}
