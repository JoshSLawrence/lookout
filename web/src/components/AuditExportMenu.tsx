import { Braces, Download, FileSpreadsheet } from "lucide-react";

import type { AuditExportFormat } from "../api/client";
import { Button, DropdownMenu, DropdownMenuItem } from "./ui";

export type ExportFormat = AuditExportFormat;

/**
 * The audit log filter bar's Export button: a menu of the formats to
 * download the filtered audit log in.
 */
export function AuditExportMenu({
  onExport,
  exporting,
  disabled,
}: {
  onExport: (format: ExportFormat) => void;
  exporting: boolean;
  /** Why exporting isn't possible now, such as a date range that's backwards. */
  disabled?: boolean;
}) {
  return (
    <DropdownMenu
      align="end"
      label="Export the filtered audit log"
      trigger={
        <Button
          size="sm"
          variant="secondary"
          icon={Download}
          loading={exporting}
          loadingLabel="Exporting…"
          // Focus comes back to it as the menu closes and the download
          // starts, so it mustn't go disabled then.
          keepFocus
          disabled={disabled}
        >
          Export
        </Button>
      }
    >
      <DropdownMenuItem
        disabled={exporting}
        icon={FileSpreadsheet}
        onSelect={() => {
          onExport("csv");
        }}
      >
        Download CSV
      </DropdownMenuItem>
      <DropdownMenuItem
        disabled={exporting}
        icon={Braces}
        onSelect={() => {
          onExport("json");
        }}
      >
        Download JSON
      </DropdownMenuItem>
    </DropdownMenu>
  );
}
