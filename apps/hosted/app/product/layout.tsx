import type { ReactNode } from "react";
import { requireSession } from "../../lib/require-session";

export default async function ProductLayout({ children }: { children: ReactNode }) {
  await requireSession("/product");
  return <div data-haiven-product="passage">{children}</div>;
}
