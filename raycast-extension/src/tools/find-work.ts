import { findWork } from "../lib/ai";
import { withAI } from "../lib/connection";

type Input = {
  /** Short title keywords, a job or run ID, profile ID or state, for example "release notes". */
  query: string;
};

export default async function tool({ query }: Input) {
  return withAI((client) => findWork(client, query));
}
