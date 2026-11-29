"use client";

import { usePathname } from "@/lib/navigation";
import { StatusIndicator } from "./status-indicator";

export function AdminPanelIndicator() {
  const pathname = usePathname();

  if (!pathname.startsWith("/admin")) {
    return null;
  }

  return <StatusIndicator variant="accent">Admin Panel</StatusIndicator>;
}
