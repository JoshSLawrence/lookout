import "@fontsource-variable/inter";
import "./index.css";

import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import { App } from "./App";
import { newQueryClient } from "./api/queries";
import { forgetUnknownPalette } from "./palette";
import { trackScrollbarWidth } from "./scrollLock";
import { browser } from "./signIn";
import { startupRedirect } from "./startup";

const root = document.getElementById("root");
if (!root) {
  throw new Error("index.html has no #root element");
}

const queryClient = newQueryClient();

forgetUnknownPalette();
trackScrollbarWidth();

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
