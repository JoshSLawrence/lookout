import { Braces, Download, FileSpreadsheet } from "lucide-react";

import { Button, DropdownMenu, DropdownMenuItem } from "./ui";

export type ExportFormat = "csv" | "json";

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
          disabled={disabled}
        >
          Export
        </Button>
      }
    >
      <DropdownMenuItem
        icon={FileSpreadsheet}
        onSelect={() => {
          onExport("csv");
        }}
      >
        Download CSV
      </DropdownMenuItem>
      <DropdownMenuItem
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
