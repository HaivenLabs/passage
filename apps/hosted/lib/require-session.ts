import { cookies } from "next/headers";
import { redirect } from "next/navigation";

type Account = { roles?: string[] };

export async function requireSession(next: "/product" | "/admin", admin = false) {
  const cookieHeader = (await cookies()).toString();
  const endpoint = process.env.PASSAGE_API_INTERNAL_URL ?? "http://api:8080";
  const response = await fetch(`${endpoint}/api/v1/account`, {
    headers: { Cookie: cookieHeader },
    cache: "no-store",
  });
  if (response.status === 401) redirect(`/login?returnTo=${encodeURIComponent(next)}`);
  if (!response.ok) throw new Error("Unable to verify your account. Please try again.");
  if (admin) {
    const account = await response.json() as Account;
    if (!account.roles?.some((role) => role === "owner" || role === "admin")) redirect("/product");
  }
}
