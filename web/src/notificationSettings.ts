import type { QueryClient } from "@tanstack/react-query";

import type {
  DigestCadence,
  DigestWeekday,
  MyTeamEmail,
  MyTeamEmailList,
  OrganizationDigest,
  TeamDigest,
  TeamEmail,
  TeamEmailGroup,
  TeamEmailReceives,
} from "./api/client";
import {
  myTeamEmailQuery,
  organizationDigestQuery,
  setMyTeamEmail,
  setOrganizationDigest,
  setTeamDigest,
  setTeamExtraAddress,
  teamDigestQuery,
  teamEmailQuery,
} from "./api/queries";
import type { SettingValues, SettingsPart } from "./components/ui";
import type { Schedule } from "./digests";

// The settings forms of the Notifications page and of a Team's
// Notifications tab (direction.md §3, Saving settings): the Organization
// digest's settings and each Team's choices of its email, on the page; the
// Team digest's settings and each extra address's switches, on the tab; by
// their keys, and the parts one Save sends.

/** The Organization digest's settings, by their keys in the form. */
export const organizationDigestKeys = {
  cadence: "organizationDigest.cadence",
  time: "organizationDigest.time",
  weekday: "organizationDigest.weekday",
  monthDay: "organizationDigest.monthDay",
  timeZone: "organizationDigest.timeZone",
} as const;

export type OrganizationDigestSettings = Schedule & { timeZone: string };

/** The Organization digest's settings as saved, for the form: unset until it loads. */
export function organizationDigestSettings(d: OrganizationDigest | undefined): SettingValues {
  const k = organizationDigestKeys;
  return {
    [k.cadence]: d?.cadence,
    [k.time]: d?.time,
    [k.weekday]: d?.weekday,
    [k.monthDay]: d?.monthDay,
    [k.timeZone]: d?.timeZone,
  };
}

/** What the form's values say of the Organization digest, once it has loaded. */
export function organizationDigestOf(values: SettingValues): OrganizationDigestSettings {
  const k = organizationDigestKeys;
  return {
    cadence: values[k.cadence] as DigestCadence,
    time: values[k.time] as string,
    weekday: values[k.weekday] as DigestWeekday,
    monthDay: values[k.monthDay] as number,
    timeZone: values[k.timeZone] as string,
  };
}

/** What the browser's time field holds once it has a whole time: 08:00. */
const wholeTime = /^\d{2}:\d{2}(:\d{2})?$/;

/** Why a digest's time, by its keys in the form, can't be saved, if it can't. */
function digestTimeError(
  values: SettingValues,
  keys: { cadence: string; time: string },
): string | undefined {
  const cadence = values[keys.cadence];
  const time = values[keys.time];
  // Not loaded yet, or off, when the time doesn't show.
  if (cadence === undefined || cadence === "off") return undefined;
  return typeof time === "string" && wholeTime.test(time)
    ? undefined
    : "Enter a time as hours and minutes, such as 08:00.";
}

/** Why the Organization digest's time can't be saved, if it can't. */
export function organizationDigestTimeError(values: SettingValues): string | undefined {
  return digestTimeError(values, organizationDigestKeys);
}

/** Whether the Organization digest, as the form has it, can't be saved. */
export function organizationDigestInvalid(values: SettingValues): boolean {
  return organizationDigestTimeError(values) !== undefined;
}

/**
 * The Organization digest, as a part of the form: one PUT of all of it,
 * whose answer is what's saved.
 */
export function organizationDigestPart(orgSlug: string): SettingsPart<SettingValues> {
  return {
    name: "Organization digest",
    keys: Object.values(organizationDigestKeys),
    queryKey: organizationDigestQuery(orgSlug).queryKey,
    save: (values) => setOrganizationDigest(orgSlug, organizationDigestOf(values)),
  };
}

/** The three groups of a Team's email. */
const groups: TeamEmailGroup[] = ["digest", "routine", "attention"];

/** One group of a Team's email, by its key in the form. */
export function teamEmailKey(teamId: string, group: TeamEmailGroup): string {
  return `teamEmail.${teamId}.${group}`;
}

/** What each Team's email the Account gets, as saved, for the form: by teamEmailKey. */
export function teamEmailSettings(list: MyTeamEmailList | undefined): SettingValues {
  const values: SettingValues = {};
  for (const t of list?.teams ?? []) {
    for (const g of groups) values[teamEmailKey(t.team.id, g)] = t.receives[g];
  }
  return values;
}

/** What the form's values say of a Team's email the Account gets. */
export function teamReceivesOf(values: SettingValues, teamId: string): TeamEmailReceives {
  return {
    digest: values[teamEmailKey(teamId, "digest")] === true,
    routine: values[teamEmailKey(teamId, "routine")] === true,
    attention: values[teamEmailKey(teamId, "attention")] === true,
  };
}

/** A Team's choices as a part of the form, after "The": "email from the Payments Team". */
export function teamEmailPartName(teamName: string): string {
  return `email from the ${teamName} Team`;
}

/** The latest request to save each Team's email choices, by Organization and Team. */
const latestTeamEmailSave = new Map<string, number>();
let teamEmailSaves = 0;

/**
 * Saves the Account's choices of a Team's email, all three groups. Its
 * answer is that Team, so it's written into the cached list of every Team,
 * cancelling any load of the list first, as the form does for a part's own
 * query: a load from before the save, landing between two Teams' answers,
 * would put back the first. Only the latest request for a Team writes its
 * answer: an earlier one answering late, as after it ran out of time,
 * would put back what was saved before.
 */
export async function saveMyTeamEmail(
  queryClient: QueryClient,
  orgSlug: string,
  teamId: string,
  receives: TeamEmailReceives,
): Promise<MyTeamEmail> {
  const listKey = myTeamEmailQuery(orgSlug).queryKey;
  const which = `${orgSlug}/${teamId}`;
  const mine = ++teamEmailSaves;
  latestTeamEmailSave.set(which, mine);
  const saved = await setMyTeamEmail(orgSlug, teamId, receives);
  if (latestTeamEmailSave.get(which) !== mine) return saved;
  await queryClient.cancelQueries({ queryKey: listKey, exact: true });
  queryClient.setQueryData<MyTeamEmailList>(listKey, (old) =>
    old ? { ...old, teams: old.teams.map((t) => (t.team.id === teamId ? saved : t)) } : old,
  );
  return saved;
}

/**
 * Each Team's choices, as a part of the form: a PUT of all three groups for
 * each Team that changed (saveMyTeamEmail). onSaved hears each Team that
 * saved, for the reload after.
 */
export function teamEmailParts(
  queryClient: QueryClient,
  orgSlug: string,
  list: MyTeamEmailList | undefined,
  onSaved?: (teamId: string) => void,
): SettingsPart<SettingValues>[] {
  const listKey = myTeamEmailQuery(orgSlug).queryKey;
  return (list?.teams ?? []).map(({ team }) => ({
    name: teamEmailPartName(team.name),
    subject: `Your email from the ${team.name} Team`,
    keys: groups.map((g) => teamEmailKey(team.id, g)),
    queryKey: listKey,
    save: async (values) => {
      await saveMyTeamEmail(queryClient, orgSlug, team.id, teamReceivesOf(values, team.id));
      onSaved?.(team.id);
      // Written already: the form writes a whole query's answer, not a Team's.
      return undefined;
    },
  }));
}

/** A Team digest's settings, by their keys in its Team's Notifications tab's form. */
export const teamDigestKeys = {
  cadence: "teamDigest.cadence",
  time: "teamDigest.time",
  weekday: "teamDigest.weekday",
  monthDay: "teamDigest.monthDay",
} as const;

/** A Team digest's settings as saved, for the form: unset until it loads. */
export function teamDigestSettings(d: TeamDigest | undefined): SettingValues {
  const k = teamDigestKeys;
  return {
    [k.cadence]: d?.cadence,
    [k.time]: d?.time,
    [k.weekday]: d?.weekday,
    [k.monthDay]: d?.monthDay,
  };
}

/** What the form's values say of a Team digest, once it has loaded. */
export function teamDigestOf(values: SettingValues): Schedule {
  const k = teamDigestKeys;
  return {
    cadence: values[k.cadence] as DigestCadence,
    time: values[k.time] as string,
    weekday: values[k.weekday] as DigestWeekday,
    monthDay: values[k.monthDay] as number,
  };
}

/** Why a Team digest's time can't be saved, if it can't. */
export function teamDigestTimeError(values: SettingValues): string | undefined {
  return digestTimeError(values, teamDigestKeys);
}

/** Whether a Team digest, as the form has it, can't be saved. */
export function teamDigestInvalid(values: SettingValues): boolean {
  return teamDigestTimeError(values) !== undefined;
}

/** A Team digest's part's name, after "The". */
export const teamDigestPartName = "Team digest";

/**
 * A Team's Team digest, as a part of its Notifications tab's form: one PUT
 * of all of it, whose answer is what's saved.
 */
export function teamDigestPart(orgSlug: string, teamId: string): SettingsPart<SettingValues> {
  return {
    name: teamDigestPartName,
    keys: Object.values(teamDigestKeys),
    queryKey: teamDigestQuery(orgSlug, teamId).queryKey,
    save: (values) => setTeamDigest(orgSlug, teamId, teamDigestOf(values)),
  };
}

/** One group of what an extra address gets, by its key in the form. */
export function extraAddressKey(addressId: string, group: TeamEmailGroup): string {
  return `extraAddress.${addressId}.${group}`;
}

/** What each of a Team's extra addresses gets, as saved, for the form: by extraAddressKey. */
export function extraAddressSettings(email: TeamEmail | undefined): SettingValues {
  const values: SettingValues = {};
  for (const a of email?.extraAddresses ?? []) {
    for (const g of groups) values[extraAddressKey(a.id, g)] = a.receives[g];
  }
  return values;
}

/** What the form's values say an extra address gets. */
export function extraAddressReceivesOf(
  values: SettingValues,
  addressId: string,
): TeamEmailReceives {
  return {
    digest: values[extraAddressKey(addressId, "digest")] === true,
    routine: values[extraAddressKey(addressId, "routine")] === true,
    attention: values[extraAddressKey(addressId, "attention")] === true,
  };
}

/** An extra address's part's name: "what it-team@contoso.example gets". */
export function extraAddressPartName(address: string): string {
  return `what ${address} gets`;
}

/**
 * Each of a Team's extra addresses, as a part of its Notifications tab's
 * form: a PATCH of all three groups for each address that changed. Its
 * answer is that address, so the part writes it into the Team's email
 * itself, cancelling any load of it first, as the form does for a part's
 * own query: a load from before the save, landing between two addresses'
 * answers, would put back the first. onSaved hears each address that
 * saved, for the reload after.
 */
export function extraAddressParts(
  queryClient: QueryClient,
  orgSlug: string,
  teamId: string,
  email: TeamEmail | undefined,
  onSaved?: (addressId: string) => void,
): SettingsPart<SettingValues>[] {
  const emailKey = teamEmailQuery(orgSlug, teamId).queryKey;
  return (email?.extraAddresses ?? []).map(({ id, address }) => ({
    name: extraAddressPartName(address),
    subject: `What ${address} gets`,
    keys: groups.map((g) => extraAddressKey(id, g)),
    queryKey: emailKey,
    save: async (values) => {
      const saved = await setTeamExtraAddress(
        orgSlug,
        teamId,
        id,
        extraAddressReceivesOf(values, id),
      );
      onSaved?.(id);
      await queryClient.cancelQueries({ queryKey: emailKey, exact: true });
      queryClient.setQueryData<TeamEmail>(emailKey, (old) =>
        old?.extraAddresses
          ? {
              ...old,
              extraAddresses: old.extraAddresses.map((x) => (x.id === id ? saved : x)),
            }
          : old,
      );
      // Written already: the form writes a whole query's answer, not an address's.
      return undefined;
    },
  }));
}
