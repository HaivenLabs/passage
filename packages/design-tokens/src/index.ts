import tokenData from "./tokens.json" with { type: "json" };

export const tokens = tokenData;

export type HaivenTokens = typeof tokens;
export type HaivenProduct = keyof typeof tokens.product;

export const productNames = Object.freeze(
  Object.keys(tokens.product) as HaivenProduct[],
);
