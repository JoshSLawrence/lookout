import "./index.css";

import { QueryClient } from "@tanstack/react-query";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import { metaQuery } from "./api/queries";
import { App } from "./App";
import { browser, publicOriginURL } from "./signIn";

const root = document.getElementById("root");
if (!root) {
  throw new Error("index.html has no #root element");
}

const queryClient = new QueryClient();

// Before anything else, move to the public base URL if the app was opened
// at another origin, such as http://127.0.0.1:8080: sign-in only works
// there. If the API doesn't answer, carry on, and let the pages report it.
let target: string | undefined;
try {
  const meta = await queryClient.query(metaQuery);
  target = publicOriginURL(window.location.href, meta.publicBaseUrl);
} catch {
  target = undefined;
}

if (target) {
  browser.replace(target);
} else {
  createRoot(root).render(
    <StrictMode>
      <App queryClient={queryClient} />
    </StrictMode>,
  );
}
