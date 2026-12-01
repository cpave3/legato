import { InlineNotice } from "../../ui/InlineNotice"

// Notices says why a dialog's buttons are off, or what failed.
export function Notices({ off, error }: { off: boolean; error: string }) {
  return <>
    {off && <InlineNotice>This is off until Legato works out states again.</InlineNotice>}
    {error && <InlineNotice variant="error">{error}</InlineNotice>}
  </>
}
