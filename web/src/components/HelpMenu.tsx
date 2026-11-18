import { useQuery } from "@tanstack/react-query";
import { BookOpen, Bug, CircleQuestionMark, Code, ShieldAlert } from "lucide-react";

import { meQuery, metaQuery } from "../api/queries";
import { bugReportURL, projectLinks } from "../projectLinks";
import {
  Button,
  DropdownMenu,
  DropdownMenuExternalLink,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuText,
} from "./ui";

/**
 * The top bar's Help menu: links to the Lookout project's documentation,
 * source code and issue tracker, and the running version, which only
 * signed-in people see. When the deployment turns the project's links off
 * (LOOKOUT_PROJECT_LINKS=false), it holds the version alone.
 */
export function HelpMenu() {
  const meta = useQuery(metaQuery);
  const me = useQuery(meQuery);
  const links = meta.data?.projectLinks === true;
  const version = me.data?.lookoutVersion;
  if (!links && version === undefined) return null;

  return (
    <DropdownMenu
      align="end"
      label="Help"
      className="w-72"
      trigger={
        <Button
          variant="ghost"
          icon={CircleQuestionMark}
          aria-label="Help"
          className="data-[state=open]:bg-surface-2 data-[state=open]:text-fg"
        />
      }
    >
      <DropdownMenuLabel>Help</DropdownMenuLabel>
      {links && (
        <>
          <DropdownMenuExternalLink href={projectLinks.docs} icon={BookOpen}>
            Documentation
          </DropdownMenuExternalLink>
          <DropdownMenuExternalLink href={projectLinks.source} icon={Code}>
            Source code on GitHub
          </DropdownMenuExternalLink>
          <DropdownMenuSeparator />
          <DropdownMenuExternalLink
            href={bugReportURL(version)}
            icon={Bug}
            description="Opens a public GitHub issue. Leave out names, IDs and URLs."
          >
            Report a bug
          </DropdownMenuExternalLink>
          <DropdownMenuExternalLink
            href={projectLinks.security}
            icon={ShieldAlert}
            description="Privately, to the maintainers."
          >
            Report a security issue
          </DropdownMenuExternalLink>
        </>
      )}
      {version !== undefined && (
        <>
          {links && <DropdownMenuSeparator />}
          <DropdownMenuText label="Lookout version">
            <span className="font-mono">{version}</span>
          </DropdownMenuText>
        </>
      )}
    </DropdownMenu>
  );
}
