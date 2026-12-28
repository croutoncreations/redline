import { prepareDraft } from "../lib/ai";
import { withAI } from "../lib/connection";

type Input = {
  /** Optional profile or account ID. Omit to list the available choices. */
  profile?: string;
};

export default async function tool({ profile }: Input) {
  return withAI((client) => prepareDraft(client, profile));
}
