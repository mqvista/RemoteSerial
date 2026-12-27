// 由 tools/i18n 生成，不要手改。每个键需要的参数；没有参数的为 undefined。
export interface MessageParams {
  'about.newer': { version: string | number }
  'access.badDecision': undefined
  'access.channelNotOnline': undefined
  'access.cutsSelf': undefined
  'access.grantNotFound': undefined
  'access.notConnected': undefined
  'access.pendingExpired': undefined
  'access.tokenNameRequired': undefined
  'access.unavailable': undefined
  'address.badDirect': undefined
  'address.badHostPort': { value: string | number }
  'address.badTailcat': undefined
  'address.empty': undefined
  'address.noFingerprint': undefined
  'address.unknown': undefined
  'app.cannotQuit': undefined
  'app.noWindow': undefined
  'capture.badName': undefined
  'capture.deleteFailed': undefined
  'capture.notFound': undefined
  'channel.badBind': { value: string | number }
  'channel.badDerpMap': { value: string | number }
  'channel.error': undefined
  'channel.off': undefined
  'channel.online': undefined
  'channel.starting': undefined
  'channel.unknown': undefined
  'config.badListen': undefined
  'config.badPort': { port: string | number }
  'config.badValue': { field: string | number; value: string | number }
  'config.hostnameRequired': undefined
  'config.invalid': undefined
  'config.listenFailed': { port: string | number }
  'config.parseFailed': { file: string | number }
  'config.portReserved': { port: string | number; user: string | number }
  'config.portUsed': { port: string | number; name: string | number }
  'config.saveFailed': undefined
  'config.tooNew': { version: string | number; supported: string | number }
  'deploy.needsSession': { action: string | number }
  'deploy.needsWindow': undefined
  'link.BAD_REQUEST': undefined
  'link.BLOCKED': undefined
  'link.BUSY': undefined
  'link.DEVICE_NOT_FOUND': undefined
  'link.DEVICE_STOPPED': undefined
  'link.PAIRING_REQUIRED': undefined
  'link.REJECTED': undefined
  'link.TOKEN_INVALID': undefined
  'link.TOKEN_REQUIRED': undefined
  'link.UNSUPPORTED': undefined
  'network.badAddress': undefined
  'proxy.addressRequired': undefined
  'proxy.badAddress': undefined
  'proxy.badPort': { value: string | number }
  'proxy.badScheme': { value: string | number }
  'proxy.noHost': { value: string | number }
  'remote.badForward': undefined
  'remote.exists': undefined
  'remote.fingerprintMismatch': undefined
  'remote.noFreePort': undefined
  'remote.notFound': undefined
  'remote.notOnline': undefined
  'remote.portInUse': { port: string | number }
  'remote.portTaken': { port: string | number }
  'remote.tailnetDenied': undefined
  'remote.tailscaleOffline': undefined
  'remote.unavailable': undefined
  'remote.unreachable': undefined
  'remote.unsupported': undefined
  'request.busy': undefined
  'request.crossSite': undefined
  'request.denied': undefined
  'request.invalid': undefined
  'request.localOnly': undefined
  'request.unknownAction': undefined
  'request.unknownIdentity': undefined
  'serial.badIdleTimeout': { name: string | number }
  'serial.badValue': { name: string | number; field: string | number; value: string | number }
  'serial.duplicateId': { id: string | number }
  'serial.idRequired': { index: string | number }
  'serial.listFailed': undefined
  'serial.noPort': { name: string | number }
  'serial.notFound': undefined
  'serial.portConflict': { name: string | number; other: string | number; port: string | number }
  'serial.unavailable': undefined
  'session.noPassword': undefined
  'session.passwordLong': undefined
  'session.passwordShort': { count: string | number }
  'session.required': undefined
  'session.tooManyAttempts': undefined
  'session.wrongPassword': undefined
  'tailscale.badBackend': { value: string | number }
  'tailscale.badRoute': { value: string | number }
  'tailscale.badTag': { tag: string | number }
  'tailscale.keyRequired': undefined
  'tailscale.localFound': undefined
  'tailscale.logoutElsewhere': undefined
  'tailscale.netcheckElsewhere': undefined
  'tailscale.notReady': undefined
  'tailscale.useLocal': undefined
  'update.badUrl': { value: string | number }
  'update.downloading': undefined
  'update.inProgress': undefined
  'update.notDownloaded': undefined
  'update.notPackage': undefined
  'update.restartFailed': undefined
  'update.unsupported': undefined
}
