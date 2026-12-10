import { GraphQLClient } from "graphql-request"

import { ConnectOpts } from "../connectOpts.js"
import { Bin } from "./bin.js"
import { engineVersion } from "./engineVersion.js"

export async function withEngineSession<T>(
  connectOpts: ConnectOpts,
  cb: (gqlClient: GraphQLClient) => Promise<T>,
): Promise<T> {
  const cliBin = process.env["_EXPERIMENTAL_DAGGER_CLI_BIN"]
  // Bare, as the release URL spells it; the archive name adds the "v" back.
  const engineConn = new Bin(cliBin, engineVersion().replace(/^v/, ""))
  const gqlClient = await engineConn.Connect(connectOpts)

  try {
    const res = await cb(gqlClient)

    return res
  } finally {
    await engineConn.Close()
  }
}
