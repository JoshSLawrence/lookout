/** How the rotation schedule's line draws each of its points: "hollow", "filled" or "lock". */
export function scheduleShapes(within: ParentNode = document): Record<string, string> {
  const points = [...within.querySelectorAll<HTMLElement>("[data-point]")];
  return Object.fromEntries(
    points.map(({ dataset }): [string, string] => [dataset.point ?? "", dataset.shape ?? ""]),
  );
}
