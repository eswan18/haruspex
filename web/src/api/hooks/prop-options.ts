import { api } from "../client";
import { keys } from "../keys";
import type { PropOptionsUpdate } from "../types.gen";

/** E19 `PUT /props/{id}/options` (`updatePropOptions`): rename a choice prop's options. 204. */
export const updatePropOptions = (input: {
  prop_id: number;
  update: PropOptionsUpdate;
}) => api.put(`/props/${input.prop_id}/options`, input.update);
// E15, E25, E26 and E47 (scores sit under competitions).
export const updatePropOptionsInvalidates = [
  keys.props.all,
  keys.forecasts.all,
  keys.competitions.all,
] as const;
