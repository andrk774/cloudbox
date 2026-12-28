/// Credentials are cleared before optional cleanup. Cleanup failures cannot
/// retain a signed-in account; a credential-store failure still propagates.
Future<void> localSignOut({
  required Future<void> Function() clearCredentials,
  required List<Future<void> Function()> cleanup,
}) async {
  await clearCredentials();
  for (final action in cleanup) {
    try {
      await action();
    } catch (_) {
      /* Account is already signed out. */
    }
  }
}
