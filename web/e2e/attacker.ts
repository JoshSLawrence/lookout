import { createServer } from "node:http";
import type { AddressInfo } from "node:net";

// A site of the attacker's for the cross-site tests: a server the test
// starts on 127.0.0.1, which is another site than the stack's public base
// URL on localhost. It's a real server rather than a routed page, so
// Chromium treats it as the loopback address it is, and the browser's
// rules for cross-site requests, rather than its local network access
// checks, decide what reaches Lookout.

export interface AttackerSite {
  origin: string;
  close: () => Promise<void>;
}

/** Starts the attacker's site, serving pages, by path, as HTML. */
export async function startAttackerSite(pages: Record<string, string>): Promise<AttackerSite> {
  const server = createServer((req, res) => {
    const page = pages[new URL(req.url ?? "/", "http://attacker.invalid").pathname];
    if (page === undefined) {
      res.writeHead(404).end();
      return;
    }
    res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" }).end(page);
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const { port } = server.address() as AddressInfo;
  return {
    origin: `http://127.0.0.1:${String(port)}`,
    close: () =>
      new Promise<void>((resolve, reject) => {
        server.close((err) => {
          if (err) reject(err);
          else resolve();
        });
      }),
  };
}
