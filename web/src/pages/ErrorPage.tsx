import { Button, Callout, PageHeader, pageWidth } from "../components/ui";
import { browser } from "../signIn";

/**
 * What a page that failed to render, or whose session couldn't be read, shows
 * instead, in the shell when the session is known. It never shows the error itself, which can be any
 * exception's text: the browser's console has that.
 */
export function ErrorPage() {
  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader title="Something went wrong" />
      <ErrorCallout />
    </main>
  );
}

/**
 * ErrorPage for a page inside another's layout, such as a routed tab: the
 * layout has the page's title, and keeps its tabs.
 */
export function ErrorCallout() {
  return (
    <Callout tone="danger" className="mt-4 first:mt-0" title="Lookout couldn’t show this page.">
      <p>
        Reload it to try again. If it keeps happening, tell whoever runs this Lookout what you were
        doing and when, so they can find the cause in its logs.
      </p>
      <Button
        size="sm"
        className="mt-2.5"
        onClick={() => {
          browser.reload();
        }}
      >
        Reload
      </Button>
    </Callout>
  );
}
