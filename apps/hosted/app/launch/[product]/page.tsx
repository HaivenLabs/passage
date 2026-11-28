"use client";

import Link from "next/link";
import { useParams } from "next/navigation";
import { useEffect, useState } from "react";
import { AuthFrame } from "../../../components/AuthFrame";
import { Loading } from "../../../components/Loading";
import type { Product } from "../../../lib/api";
import { passageApi, PassageApiError, productName } from "../../../lib/api";

export const dynamic = "force-dynamic";

export default function LaunchPage() {
  const params = useParams<{ product: string }>();
  const product = (params.product ?? "") as Product;
  const [error, setError] = useState("");
  const [label, setLabel] = useState("Checking your access…");
  useEffect(() => {
    let cancelled = false;
    if (product === "passage") {
      setLabel("Passage is ready.");
      return () => {
        cancelled = true;
      };
    }
    if (product !== "qurl" && product !== "heard") {
      setError("That product is not available.");
      return () => {
        cancelled = true;
      };
    }
    (async () => {
      const session = await passageApi.me();
      if (product === "qurl" && !session.activeOrganization && !session.organizations?.length) {
        await passageApi.provisionProductAccess({ product_key: "qurl", organization_name: "My qurl workspace" });
      }
      await passageApi.issueProductToken(product);
    })()
      .then(() => {
        if (cancelled) return;
        const destination =
          product === "qurl" ? process.env.NEXT_PUBLIC_QURL_URL : process.env.NEXT_PUBLIC_HEARD_URL;
        if (destination) {
          setLabel(`Opening ${productName(product)}…`);
          window.location.assign(destination);
        } else
          setLabel(`${productName(product)} access is confirmed. Set the product URL to continue.`);
      })
      .catch((e) => {
        if (!cancelled)
          setError(
            e instanceof PassageApiError ? e.message : "We could not verify product access.",
          );
      });
    return () => {
      cancelled = true;
    };
  }, [product]);
  if (error)
    return (
      <AuthFrame
        eyebrow="Product access"
        title="Almost there"
        description="Passage protects every Haiven workspace with clear, shared access rules."
      >
        <div className="notice error">{error}</div>
        <p className="subtitle" style={{ marginTop: 22 }}>
          Try switching to another workspace, or ask an organization admin to grant access.
        </p>
        <div style={{ display: "flex", gap: 10, flexWrap: "wrap" }}>
          <Link className="button" href="/admin">
            Switch workspace
          </Link>
          <Link className="button secondary" href="/product">
            Back to account
          </Link>
        </div>
      </AuthFrame>
    );
  return (
    <AuthFrame
      eyebrow="Product access"
      title={`Opening ${productName(product)}`}
      description="Your secure Passage session is being carried into the product."
    >
      <Loading label={label} />
      <p style={{ textAlign: "center", marginTop: 18 }}>
        <Link className="small-link" href="/product">
          Cancel and return to account
        </Link>
      </p>
    </AuthFrame>
  );
}
