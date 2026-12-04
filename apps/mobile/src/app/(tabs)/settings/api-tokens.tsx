import { Redirect } from 'expo-router'

/** API tokens are on the API & MCP page now; old links still work. */
export default function ApiTokensMoved() {
  return <Redirect href="/settings/api" />
}
