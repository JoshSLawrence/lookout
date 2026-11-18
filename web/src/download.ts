import type { Download } from "./api/queries";

/** Hands a downloaded file to the browser to save, under its name. */
export function saveDownload({ blob, fileName }: Download) {
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = fileName;
  document.body.append(link);
  link.click();
  link.remove();
  // After the click has started the download.
  setTimeout(() => {
    URL.revokeObjectURL(url);
  }, 0);
}
