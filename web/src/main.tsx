import "@fontsource-variable/inter";
import "./index.css";

import { QueryClient } from "@tanstack/react-query";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import { App } from "./App";
import { forgetUnknownPalette } from "./palette";
import { browser } from "./signIn";
import { startupRedirect } from "./startup";

const root = document.getElementById("root");
if (!root) {
  throw new Error("index.html has no #root element");
}

const queryClient = new QueryClient();

forgetUnknownPalette();

// Before anything else, move to the public base URL if the app was opened
// at another origin: sign-in only works there.
const target = await startupRedirect(queryClient, window.location.href);

if (target) {
  browser.replace(target);
} else {
  createRoot(root).render(
    <StrictMode>
      <App queryClient={queryClient} />
    </StrictMode>,
  );
}
