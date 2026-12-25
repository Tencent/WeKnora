import { isNavigationFailure, NavigationFailureType, type Router } from 'vue-router'

/**
 * Navigate to the new-chat page and report whether its composer should
 * receive a handoff (a pre-filled question, a selected agent, …).
 *
 * The handoff has to wait for the navigation — route-update hooks clear the
 * old draft — but must not run when the navigation never lands: `router.push`
 * resolves rather than rejects when a newer navigation cancels this one, so
 * the outcome has to be checked before acting on "arrival". A duplicated
 * navigation still targets the composer already on this page.
 */
export function navigateToNewChat(router: Router): Promise<boolean> {
  return router.push('/platform/creatChat').then((failure) =>
    router.currentRoute.value.path === '/platform/creatChat' &&
    (!failure || isNavigationFailure(failure, NavigationFailureType.duplicated)),
  )
}
