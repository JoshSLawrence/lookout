/** How the rotation schedule's line draws each of its points: "hollow", "filled" or "lock". */
export function scheduleShapes(within: ParentNode = document): Record<string, string> {
  const points = [...within.querySelectorAll<HTMLElement>("[data-point]")];
  return Object.fromEntries(
    points.map(({ dataset }): [string, string] => [dataset.point ?? "", dataset.shape ?? ""]),
  );
}

/** The colour of one of its points: "text-fg-2", a grey, for a lock of a level above. */
export function scheduleColour(point: string, within: ParentNode = document): string | undefined {
  const drawn = within.querySelector(`[data-point="${point}"]`);
  return /text-\S+/.exec(drawn?.className ?? "")?.[0];
}
