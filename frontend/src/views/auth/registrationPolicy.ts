/** Whether the login page may offer password registration. */
export function canRegister(
  mode: string,
  hasValidInvitation: boolean,
  bootstrapAdminSetupRequired = false,
): boolean {
  return (
    bootstrapAdminSetupRequired ||
    mode === 'self_serve' ||
    (mode === 'invite_register' && hasValidInvitation)
  )
}
