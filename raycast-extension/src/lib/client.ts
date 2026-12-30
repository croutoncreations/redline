import { lstat, readFile } from "node:fs/promises";
import { homedir } from "node:os";
import { dirname, isAbsolute, join } from "node:path";
import type {
  Dashboard,
  Job,
  NewJob,
  Profile,
  Run,
  SearchDashboard,
} from "./types";
import { localRequest } from "./transport";

export type ConnectionIssue = "token" | "offline" | "auth" | "config" | "api";

export class RedlineError extends Error {
  constructor(
    public readonly issue: ConnectionIssue,
    message: string,
    public readonly status?: number,
  ) {
    super(message);
    this.name = "RedlineError";
  }
}

export interface ConnectionOptions {
  apiUrl?: string;
  tokenFile?: string;
  timeoutMs?: number;
}

// Reject remote destinations before reading a credential. Never follow redirects.
export function localOrigin(input = "http://127.0.0.1:7436"): string {
  try {
    const url = new URL(input);
    if (
      url.protocol !== "http:" ||
      !["127.0.0.1", "localhost", "[::1]"].includes(url.hostname) ||
      url.username ||
      url.password ||
      url.search ||
      url.hash ||
      (url.pathname !== "/" && url.pathname !== "")
    )
      throw new Error();
    return url.origin;
  } catch {
    throw new RedlineError(
      "config",
      "Use an HTTP loopback URL such as http://127.0.0.1:7436, without a path, credentials, or query.",
    );
  }
}

export function tokenPath(input?: string): string {
  const value =
    input?.trim() || "~/Library/Application Support/Redline/api-token";
  const path = value.startsWith("~/") ? join(homedir(), value.slice(2)) : value;
  if (!isAbsolute(path))
    throw new RedlineError(
      "config",
      "API Token File must be an absolute path or start with ~/.",
    );
  return path;
}

export function jobBody(input: NewJob) {
  const prompt = input.prompt.trim();
  if (!prompt) throw new Error("Enter instructions for the agent.");
  if (Buffer.byteLength(prompt, "utf8") > 256 * 1024)
    throw new Error(
      "Instructions exceed 256 KiB. Shorten them before queueing.",
    );
  if (!input.profile.trim()) throw new Error("Choose an execution profile.");
  const tier = input.tier || "behind";
  if (!["behind", "well_behind", "expiring", "firesale"].includes(tier))
    throw new Error("Choose a valid dispatch tier.");
  return {
    name:
      input.name?.trim() ||
      Array.from(prompt.split(/[\r\n]/)[0])
        .slice(0, 80)
        .join(""),
    prompt,
    execution_profile_id: input.profile,
    type: "one_off",
    dispatch_tier: tier,
    priority: 50,
    enabled: !input.draft,
  };
}

export class RedlineClient {
  readonly origin: string;
  private readonly credentialPath: string;

  constructor(private readonly options: ConnectionOptions = {}) {
    this.origin = localOrigin(options.apiUrl?.trim() || undefined);
    this.credentialPath = tokenPath(options.tokenFile);
  }

  // Keep in sync with internal/cli/launcher_socket.go. Never send the
  // bearer to a TCP listener, even if an older app occupies the right port.
  private async launcherSocket(): Promise<string> {
    const root = dirname(this.credentialPath);
    const directory = join(root, ".launcher");
    const port = this.origin.match(/:(\d+)$/)?.[1] ?? "80";
    const socket = join(directory, port + ".sock");
    const uid = process.geteuid?.();
    const [parent, dir, file] = await Promise.all([
      lstat(root),
      lstat(directory),
      lstat(socket),
    ]);
    if (
      uid === undefined ||
      parent.uid !== uid ||
      !parent.isDirectory() ||
      (parent.mode & 0o022) !== 0 ||
      dir.uid !== uid ||
      !dir.isDirectory() ||
      (dir.mode & 0o077) !== 0 ||
      file.uid !== uid ||
      file.isSymbolicLink()
    )
      throw new Error("Unsafe Redline launcher socket.");
    return socket;
  }

  private async credential(): Promise<string> {
    try {
      const token = (await readFile(this.credentialPath, "utf8")).trim();
      if (token.length < 32 || token.length > 256 || /\s/.test(token))
        throw new Error();
      return token;
    } catch {
      throw new RedlineError(
        "token",
        "Redline's API token could not be read. Launch Redline once, or set API Token File to the api-token beside your service configuration.",
      );
    }
  }

  async request<T>(path: string, method = "GET", body?: unknown): Promise<T> {
    // Reject only whole dot segments, including URL-encoded forms. Dots
    // inside a Redline account ID are literal, as are dots in query values.
    const pathname = path.split("?", 1)[0];
    if (
      !path.startsWith("/v1/") ||
      pathname.includes("\\") ||
      pathname.split("/").some((segment) => /^(?:\.|%2e){1,2}$/i.test(segment))
    )
      throw new Error("Invalid Redline endpoint.");
    const token = await this.credential();
    try {
      const response = await localRequest(
        await this.launcherSocket(),
        this.origin + path,
        token,
        method,
        body,
        this.options.timeoutMs ?? 5000,
      );
      if (response.status === 401 || response.status === 403) {
        throw new RedlineError(
          "auth",
          "Redline rejected this credential. Check that Service URL and API Token File belong to the same running service.",
        );
      }
      if (response.status < 200 || response.status >= 300)
        throw new RedlineError(
          "api",
          `Redline returned HTTP ${response.status}. Open Redline to check the job or service configuration.`,
          response.status,
        );
      if (response.status === 204) return undefined as T;
      try {
        return JSON.parse(response.body) as T;
      } catch {
        throw new RedlineError(
          "api",
          "The service returned an unreadable response. Check the port and update Redline.",
        );
      }
    } catch (error) {
      if (error instanceof RedlineError) throw error;
      // Transport exceptions can contain URLs or request details. Do not expose them.
      throw new RedlineError(
        "offline",
        "Cannot reach Redline. Update and open Redline on this Mac. The extension requires its private launcher socket. Check Service URL and API Token File for custom installs.",
      );
    }
  }

  async supportsLinks(): Promise<boolean> {
    const health = await this.request<{ dashboard_launch?: string }>(
      "/v1/health",
    );
    return health?.dashboard_launch === "v1";
  }

  async isDemo(): Promise<boolean> {
    const data = await this.request<Pick<Dashboard, "demo" | "generated_at">>(
      "/v1/dashboard?fields=demo",
    );
    if (typeof data?.generated_at !== "string")
      throw new RedlineError(
        "api",
        "Check the service address and update Redline.",
      );
    return data.demo?.synthetic === true;
  }

  async dashboard(): Promise<Dashboard>;
  async dashboard(view: "search"): Promise<SearchDashboard>;
  async dashboard(view?: "search"): Promise<Dashboard> {
    const data = await this.request<Dashboard>(
      "/v1/dashboard?fields=providers,scheduler,demo" +
        (view === "search" ? ",tasks" : ""),
    );
    if (
      !data ||
      !Array.isArray(data.providers) ||
      (view === "search" && !("tasks" in data && Array.isArray(data.tasks))) ||
      typeof data.scheduler?.enabled !== "boolean"
    ) {
      throw new RedlineError(
        "api",
        "This does not look like a compatible Redline service. Check the port and update Redline.",
      );
    }
    return data;
  }

  async profiles(): Promise<Profile[]> {
    const profiles = await this.request<Profile[] | null>("/v1/profiles");
    if (profiles !== null && !Array.isArray(profiles))
      throw new RedlineError(
        "api",
        "Redline returned an invalid profile list. Update Redline.",
      );
    return profiles ?? [];
  }

  async runs(): Promise<Run[]> {
    const runs = await this.request<Run[] | null>("/v1/runs?limit=100");
    if (runs !== null && !Array.isArray(runs))
      throw new RedlineError(
        "api",
        "Redline returned an invalid run list. Update Redline.",
      );
    return runs ?? [];
  }

  createJob(input: NewJob): Promise<Job> {
    return this.request<Job>("/v1/tasks", "POST", jobBody(input));
  }

  setPaused(id: string, paused: boolean): Promise<void> {
    return this.request(
      `/v1/providers/${encodeURIComponent(id)}/${paused ? "pause" : "resume"}`,
      "POST",
    );
  }

  async logs(id: string, stream: "stdout" | "stderr"): Promise<string> {
    try {
      const log = await this.request<{ content: string }>(
        `/v1/runs/${encodeURIComponent(id)}/logs?stream=${stream}&tail_bytes=16384`,
      );
      return log.content || "(empty)";
    } catch (error) {
      if (error instanceof RedlineError && error.status === 404)
        return "Log not available for this run yet.";
      throw error;
    }
  }

  async openDashboard(
    openURL: (url: string) => Promise<unknown>,
    target?: { kind: "jobs" | "runs"; id: string },
  ): Promise<void> {
    const route = target
      ? `/${target.kind}/${encodeURIComponent(target.id)}`
      : "";
    let launch: { code?: string; demo?: boolean };
    let legacy = false;
    try {
      launch = await this.request("/v1/dashboard/launch", "POST");
    } catch (error) {
      if (
        !(
          error instanceof RedlineError &&
          (error.status === 404 || error.status === 405)
        )
      )
        throw error;
      if (target)
        throw new RedlineError(
          "api",
          "Update Redline to open this link or use the result preview.",
        );
      // Older installations can use an existing browser cookie or the local sign-in guide.
      legacy = true;
      launch = {};
    }
    let path = "/";
    if (launch?.demo === true) {
      if (route) path += "#" + route;
    } else if (
      typeof launch?.code === "string" &&
      /^[A-Za-z0-9_-]{43}$/.test(launch.code)
    ) {
      // Explicit fragment works with both Node and Tinycast's URL shim.
      path = "/launch#" + launch.code + route;
    } else if (!legacy) {
      throw new RedlineError(
        "api",
        "Update Redline and try opening the dashboard again.",
      );
    }
    try {
      await openURL(this.origin + path);
    } catch {
      throw new Error(
        "Could not open the dashboard. Open the Redline app instead.",
      );
    }
  }
}
