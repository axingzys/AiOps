// Preference ownership is only a browser storage boundary, never an authorization check.
export function userPreferenceScope(token?: string): string {
  try {
    const current = token ?? localStorage.getItem('token') ?? ''
    if (!current) return ''
    const claims = JSON.parse(atob(current.split('.')[1]!.replace(/-/g, '+').replace(/_/g, '/')))
    return claims.user_id ? `user-${claims.user_id}` : ''
  } catch { return '' }
}
