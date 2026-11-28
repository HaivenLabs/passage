import type { ReactNode } from "react";
import { requireSession } from "../../lib/require-session";

export default async function AdminLayout({ children }: { children: ReactNode }) {
  await requireSession("/admin", true);
  return <div data-haiven-product="passage">{children}</div>;
}
