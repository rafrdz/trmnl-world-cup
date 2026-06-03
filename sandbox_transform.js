// Sandbox Transform for the World Cup 2026 TRMNL plugin.
//
// When using the webhook strategy, the server already returns
// transformed data. This passthrough ensures compatibility.
//
// See: https://docs.trmnl.com for sandbox transform documentation.

function transform(input) {
  return {
    matches: input.matches || [],
    standings: input.standings || [],
  };
}
