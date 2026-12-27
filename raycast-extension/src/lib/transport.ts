import { spawn } from "node:child_process";

const MAX_RESPONSE_BYTES = 8 * 1024 * 1024;

// curl config quoting is independent of shell quoting. No shell is involved.
function configValue(value: string): string {
  return `"${value.replace(/\\/g, "\\\\").replace(/"/g, '\\"').replace(/\n/g, "\\n").replace(/\r/g, "\\r").replace(/\t/g, "\\t")}"`;
}

// Tinycast 0.17's fetch/http bridge does not preserve redirect or abort options.
// Use the same bounded, non-redirecting system transport in both launchers.
// The credential and payload travel through stdin, never process arguments.
export function localRequest(
  socket: string,
  url: string,
  token: string,
  method: string,
  body: unknown,
  timeoutMs: number,
): Promise<{ status: number; body: string }> {
  const lines = [
    "silent",
    "show-error",
    "globoff",
    'noproxy = "*"',
    'proto = "=http"',
    `max-time = ${configValue(String(timeoutMs / 1000))}`,
    `max-filesize = ${MAX_RESPONSE_BYTES}`,
    `url = ${configValue(url)}`,
    `request = ${configValue(method)}`,
    `header = ${configValue(`Authorization: Bearer ${token}`)}`,
    'header = "Accept: application/json"',
    `write-out = ${configValue("\n%{http_code}")}`,
  ];
  if (body !== undefined) {
    lines.push(
      'header = "Content-Type: application/json"',
      `data-raw = ${configValue(JSON.stringify(body))}`,
    );
  }
  return new Promise((resolve, reject) => {
    // --disable must be first: ignore ~/.curlrc, including any redirect options.
    const child = spawn(
      "/usr/bin/curl",
      ["--disable", "--unix-socket", socket, "--config", "-"],
      {
        stdio: ["pipe", "pipe", "pipe"],
      },
    );
    const chunks: Buffer[] = [];
    let size = 0;
    let finished = false;
    const fail = () => {
      if (finished) return;
      finished = true;
      clearTimeout(timer);
      child.kill();
      reject(new Error("Local Redline request failed."));
    };
    const timer = setTimeout(fail, timeoutMs + 1000);
    child.on("error", fail);
    child.stdin.on("error", fail);
    // Drain stderr without exposing URLs, credentials, or response contents.
    child.stderr.on("data", () => undefined);
    child.stdout.on("data", (chunk: Buffer) => {
      size += chunk.length;
      if (size > MAX_RESPONSE_BYTES + 4) {
        fail();
        return;
      }
      chunks.push(Buffer.from(chunk));
    });
    child.on("close", (code) => {
      if (finished) return;
      if (code !== 0) {
        fail();
        return;
      }
      const output = Buffer.concat(chunks).toString("utf8");
      const boundary = output.lastIndexOf("\n");
      const status = Number(output.slice(boundary + 1));
      if (
        boundary < 0 ||
        !Number.isInteger(status) ||
        status < 100 ||
        status > 599
      ) {
        fail();
        return;
      }
      finished = true;
      clearTimeout(timer);
      resolve({ status, body: output.slice(0, boundary) });
    });
    child.stdin.end(lines.join("\n") + "\n");
  });
}
