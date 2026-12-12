// Match Core's external connection catalog without owning its settings queries.
export const integrationKeys = {
  catalog: (kind: "external-connections") => ["integrations", kind] as const,
};
