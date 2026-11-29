import { api } from "../client";
import { keys } from "../keys";
import type { ResolveRequest } from "../types.gen";

/*
 * Resolutions and voids (API.md §4.6). All three change what E14, E15, E20,
 * E24, E25, E26, E46 and E47 say, so they share one invalidation list.
 */
export const resolutionInvalidates = [
  keys.props.all,
  keys.forecasts.all,
  keys.competitions.all,
] as const;

/** E27 `PUT /props/{id}/resolution` (`resolveProp`): resolve, void or overwrite. 204. */
export const resolveProp = (input: {
  prop_id: number;
  request: ResolveRequest;
}) => api.put(`/props/${input.prop_id}/resolution`, input.request);
export const resolvePropInvalidates = resolutionInvalidates;

/** E28 `DELETE /props/{id}/resolution` (`unresolveProp`). 204. */
export const unresolveProp = (propId: number) =>
  api.delete(`/props/${propId}/resolution`);
export const unresolvePropInvalidates = resolutionInvalidates;

/** E29 `DELETE /resolutions/{id}` (`deleteResolution`): by the resolution's own id. 204. */
export const deleteResolution = (resolutionId: number) =>
  api.delete(`/resolutions/${resolutionId}`);
export const deleteResolutionInvalidates = resolutionInvalidates;
