import { http, HttpResponse, type HttpHandler } from "msw";

import type { Category } from "@/api/types.gen";

import { categoryList } from "./builders";
import { apiPath } from "./http";

/** E30. */
export function categoriesHandlers(
  categories: Category[] = categoryList,
): HttpHandler[] {
  return [http.get(apiPath("/categories"), () => HttpResponse.json(categories))];
}
