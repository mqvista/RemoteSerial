// 由 tools/i18n 生成，不要手改。每个键需要的参数；没有参数的为 undefined。
export interface MessageParams {
  'about.built': undefined
  'about.commit': undefined
  'about.dataDir': undefined
  'about.dependencies': undefined
  'about.newer': { version: string | number }
  'about.path': undefined
  'about.program': undefined
  'about.uptime': undefined
  'access.allowAtOnce': undefined
  'access.approve': undefined
  'access.approveOnce': undefined
  'access.authorized': undefined
  'access.badDecision': undefined
  'access.block': undefined
  'access.blocked': undefined
  'access.channelNotOnline': undefined
  'access.connected': undefined
  'access.credential': undefined
  'access.cutsSelf': undefined
  'access.grantNotFound': undefined
  'access.lastSeen': undefined
  'access.needApproval': undefined
  'access.newDevices': undefined
  'access.newToken': undefined
  'access.notConnected': undefined
  'access.once': undefined
  'access.openBanner': undefined
  'access.openText': undefined
  'access.pending': undefined
  'access.pendingExpired': undefined
  'access.reject': undefined
  'access.revoke': undefined
  'access.revokeText': { name: string | number }
  'access.token': undefined
  'access.tokenNameRequired': undefined
  'access.tokenOnce': undefined
  'access.unavailable': undefined
  'access.unblock': undefined
  'access.unblockText': { name: string | number }
  'access.unused': undefined
  'access.using': undefined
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
  'capture.deleteTitle': undefined
  'capture.file': undefined
  'capture.notFound': undefined
  'capture.notRunning': undefined
  'capture.running': undefined
  'capture.scope': undefined
  'capture.start': undefined
  'capture.stop': undefined
  'capture.thisPort': undefined
  'channel.allow': undefined
  'channel.badBind': { value: string | number }
  'channel.badDerpMap': { value: string | number }
  'channel.channel': undefined
  'channel.channels': undefined
  'channel.direct': undefined
  'channel.directPath': undefined
  'channel.error': undefined
  'channel.fingerprint': undefined
  'channel.incoming': undefined
  'channel.localAddress': undefined
  'channel.off': undefined
  'channel.online': undefined
  'channel.path': undefined
  'channel.relay': { name: string | number }
  'channel.relays': undefined
  'channel.starting': undefined
  'channel.unknown': undefined
  'channel.users': undefined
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
  'deploy.added': undefined
  'deploy.adminPrompt': undefined
  'deploy.asAdmin': undefined
  'deploy.atLogin': undefined
  'deploy.autoLogon': undefined
  'deploy.bootOff': undefined
  'deploy.bootOn': undefined
  'deploy.canceled': undefined
  'deploy.components': undefined
  'deploy.customData': { path: string | number }
  'deploy.firewall': undefined
  'deploy.firewallBlocks': undefined
  'deploy.installService': undefined
  'deploy.interrupts': undefined
  'deploy.needsSession': { action: string | number }
  'deploy.needsWindow': undefined
  'deploy.noApp': undefined
  'deploy.notAdded': undefined
  'deploy.onlyWindow': undefined
  'deploy.program': undefined
  'deploy.removeService': undefined
  'deploy.removeText': undefined
  'deploy.repair': undefined
  'deploy.restarting': undefined
  'deploy.service': undefined
  'deploy.startFailed': undefined
  'deploy.startup': undefined
  'deploy.stopRemoteText': undefined
  'deploy.stopService': undefined
  'deploy.uninstall': undefined
  'deploy.uninstallData': undefined
  'deploy.uninstallText': undefined
  'forward.addTitle': undefined
  'forward.badProtocol': { value: string | number }
  'forward.connections': { count: string | number }
  'forward.delete': undefined
  'forward.deleteText': { name: string | number }
  'forward.enterTarget': undefined
  'forward.interrupts': { count: string | number }
  'forward.notFound': undefined
  'forward.onlyTcp': undefined
  'forward.ownPort': undefined
  'forward.portForwarding': undefined
  'forward.protocolFixed': undefined
  'forward.target': undefined
  'forward.tooMany': { count: string | number }
  'forward.unavailable': undefined
  'forward.unreachable': { target: string | number }
  'link.BAD_REQUEST': undefined
  'link.BLOCKED': undefined
  'link.BUSY': undefined
  'link.DEVICE_ABSENT': undefined
  'link.DEVICE_FAILED': undefined
  'link.DEVICE_NOT_FOUND': undefined
  'link.DEVICE_STOPPED': undefined
  'link.PAIRING_REQUIRED': undefined
  'link.REJECTED': undefined
  'link.TARGET_UNREACHABLE': undefined
  'link.TOKEN_INVALID': undefined
  'link.TOKEN_REQUIRED': undefined
  'link.UNSUPPORTED': undefined
  'log.andAbove': { level: string | number }
  'log.debug': undefined
  'log.error': undefined
  'log.fields': undefined
  'log.info': undefined
  'log.level': undefined
  'log.message': undefined
  'log.pause': undefined
  'log.warn': undefined
  'menu.close': undefined
  'menu.copy': undefined
  'menu.cut': undefined
  'menu.edit': undefined
  'menu.hide': undefined
  'menu.minimize': undefined
  'menu.ok': undefined
  'menu.paste': undefined
  'menu.quit': undefined
  'menu.redo': undefined
  'menu.reload': undefined
  'menu.selectAll': undefined
  'menu.undo': undefined
  'menu.view': undefined
  'menu.window': undefined
  'nav.about': undefined
  'nav.access': undefined
  'nav.addDevice': undefined
  'nav.addRemote': undefined
  'nav.label': undefined
  'nav.localDevices': undefined
  'nav.logs': undefined
  'nav.network': undefined
  'nav.overview': undefined
  'nav.remoteDevices': undefined
  'nav.settings': undefined
  'network.badAddress': undefined
  'overview.pending': { count: string | number }
  'overview.reconnecting': undefined
  'overview.unreachable': undefined
  'proxy.addressRequired': undefined
  'proxy.applied': undefined
  'proxy.applying': undefined
  'proxy.badAddress': undefined
  'proxy.badPort': { value: string | number }
  'proxy.badScheme': { value: string | number }
  'proxy.forTailscale': undefined
  'proxy.forUpdate': undefined
  'proxy.noHost': { value: string | number }
  'proxy.proxy': undefined
  'proxy.scriptUnsupported': { file: string | number }
  'remote.addTitle': undefined
  'remote.address': undefined
  'remote.badForward': undefined
  'remote.byAddress': undefined
  'remote.computer': undefined
  'remote.connect': undefined
  'remote.connecting': undefined
  'remote.connection': undefined
  'remote.delete': undefined
  'remote.deleteText': { name: string | number }
  'remote.devices': undefined
  'remote.disconnect': undefined
  'remote.exists': undefined
  'remote.fingerprintMismatch': undefined
  'remote.found': undefined
  'remote.localPort': undefined
  'remote.noFreePort': undefined
  'remote.notFound': undefined
  'remote.notOnline': undefined
  'remote.off': undefined
  'remote.offline': undefined
  'remote.online': undefined
  'remote.openAdmin': undefined
  'remote.pairing': undefined
  'remote.portInUse': { port: string | number }
  'remote.portTaken': { port: string | number }
  'remote.refused': undefined
  'remote.remote': undefined
  'remote.retry': undefined
  'remote.searching': undefined
  'remote.tailnetDenied': undefined
  'remote.tailscaleOffline': undefined
  'remote.token': undefined
  'remote.unavailable': undefined
  'remote.unreachable': undefined
  'remote.unsupported': undefined
  'request.busy': undefined
  'request.crossSite': undefined
  'request.denied': undefined
  'request.invalid': undefined
  'request.localOnly': undefined
  'request.needsRoot': undefined
  'request.unknownAction': undefined
  'request.unknownIdentity': undefined
  'request.unknownName': { name: string | number }
  'screen.approve': undefined
  'screen.bridges': undefined
  'screen.client': undefined
  'screen.connecting': undefined
  'screen.console': undefined
  'screen.error': undefined
  'screen.login': undefined
  'screen.missing': undefined
  'screen.offline': undefined
  'screen.online': undefined
  'screen.rx': undefined
  'screen.state': undefined
  'screen.tx': undefined
  'serial.absent': undefined
  'serial.access': undefined
  'serial.adapter': undefined
  'serial.addTitle': undefined
  'serial.badIdleTimeout': { name: string | number }
  'serial.badValue': { name: string | number; field: string | number; value: string | number }
  'serial.baud': undefined
  'serial.busy': undefined
  'serial.busyElsewhere': undefined
  'serial.busyShared': { port: string | number; name: string | number }
  'serial.byPort': undefined
  'serial.byUsb': undefined
  'serial.chip': undefined
  'serial.choosePort': undefined
  'serial.dataBits': { count: string | number }
  'serial.delete': undefined
  'serial.deleteText': { name: string | number }
  'serial.device': undefined
  'serial.disconnectUser': undefined
  'serial.disconnected': undefined
  'serial.dropUser': undefined
  'serial.duplicateId': { id: string | number }
  'serial.error': undefined
  'serial.frame': undefined
  'serial.idRequired': { index: string | number }
  'serial.identifyBy': undefined
  'serial.idle': undefined
  'serial.idleTimeout': undefined
  'serial.interrupts': { user: string | number }
  'serial.keepUser': undefined
  'serial.lines': undefined
  'serial.listFailed': undefined
  'serial.localPort': undefined
  'serial.networkPort': undefined
  'serial.noChannel': undefined
  'serial.noPort': { name: string | number }
  'serial.notFound': undefined
  'serial.notOpen': undefined
  'serial.notRfc2217': { address: string | number }
  'serial.openAlways': undefined
  'serial.openOnUse': undefined
  'serial.openWhen': undefined
  'serial.openedOnUse': undefined
  'serial.ownPort': undefined
  'serial.params': undefined
  'serial.parity': undefined
  'serial.parityEven': undefined
  'serial.parityNone': undefined
  'serial.parityOdd': undefined
  'serial.portConflict': { name: string | number; other: string | number; port: string | number }
  'serial.portMissing': undefined
  'serial.protocol': undefined
  'serial.rawOnly': undefined
  'serial.rawTcp': undefined
  'serial.recordings': undefined
  'serial.reject': undefined
  'serial.replace': undefined
  'serial.rules': undefined
  'serial.rx': undefined
  'serial.sameDevice': { name: string | number }
  'serial.secondsUnit': undefined
  'serial.serialNumber': undefined
  'serial.serialPort': undefined
  'serial.source': undefined
  'serial.startSharing': undefined
  'serial.startsLater': undefined
  'serial.stopBits': { count: string | number }
  'serial.stopBitsLabel': undefined
  'serial.stopSharing': undefined
  'serial.stopped': undefined
  'serial.thisComputer': undefined
  'serial.totals': undefined
  'serial.traffic': undefined
  'serial.tx': undefined
  'serial.unavailable': undefined
  'serial.unreachable': { address: string | number }
  'serial.usbId': undefined
  'serial.usbNotFound': undefined
  'serial.used': undefined
  'serial.usedBy': { name: string | number }
  'serial.user': undefined
  'serial.viewers': undefined
  'serial.whenInUse': undefined
  'serial.whenLost': undefined
  'serial.whenUnplugged': undefined
  'session.login': undefined
  'session.logout': undefined
  'session.noPassword': undefined
  'session.password': undefined
  'session.passwordLong': undefined
  'session.passwordShort': { count: string | number }
  'session.required': undefined
  'session.tooManyAttempts': undefined
  'session.wrongPassword': undefined
  'settings.console': undefined
  'settings.consolePort': undefined
  'settings.followSystem': undefined
  'settings.general': undefined
  'settings.inSettings': undefined
  'settings.lan': undefined
  'settings.lanPassword': undefined
  'settings.lanSelf': undefined
  'settings.language': undefined
  'settings.logLevel': undefined
  'settings.names': undefined
  'settings.restartNeeded': undefined
  'setup.firewall': undefined
  'setup.removeData': undefined
  'setup.removeDriver': undefined
  'subnet.addTitle': undefined
  'subnet.approved': undefined
  'subnet.enterSubnet': undefined
  'subnet.everyNode': undefined
  'subnet.interface': undefined
  'subnet.localAddress': undefined
  'subnet.luciManaged': undefined
  'subnet.physical': undefined
  'subnet.reached': { ms: string | number }
  'subnet.result': undefined
  'subnet.share': undefined
  'subnet.shared': undefined
  'subnet.stopText': { subnet: string | number }
  'subnet.subnet': undefined
  'subnet.target': undefined
  'subnet.test': undefined
  'subnet.waiting': undefined
  'tailcat.region': undefined
  'tailcat.reset': undefined
  'tailcat.resetText': { count: string | number }
  'tailscale.alreadyRunning': undefined
  'tailscale.approveInAdmin': undefined
  'tailscale.authKey': undefined
  'tailscale.badBackend': { value: string | number }
  'tailscale.badRoute': { value: string | number }
  'tailscale.badTag': { tag: string | number }
  'tailscale.browserLogin': undefined
  'tailscale.captivePortal': undefined
  'tailscale.command': undefined
  'tailscale.connectable': undefined
  'tailscale.controlServer': undefined
  'tailscale.diagnosis': undefined
  'tailscale.embedded': undefined
  'tailscale.enableInLuci': undefined
  'tailscale.error': undefined
  'tailscale.firewallFailed': undefined
  'tailscale.firewallMissing': undefined
  'tailscale.getLink': undefined
  'tailscale.hardNat': undefined
  'tailscale.install': undefined
  'tailscale.installElsewhere': undefined
  'tailscale.installFailed': { name: string | number }
  'tailscale.keyExpiry': undefined
  'tailscale.keyInvalid': undefined
  'tailscale.keyLogin': undefined
  'tailscale.keyRequired': undefined
  'tailscale.linkExpired': undefined
  'tailscale.localFailed': undefined
  'tailscale.localFound': undefined
  'tailscale.localMissing': undefined
  'tailscale.localNotRunning': undefined
  'tailscale.localSetup': undefined
  'tailscale.loginAgain': undefined
  'tailscale.loginFailed': undefined
  'tailscale.loginLink': undefined
  'tailscale.logoutElsewhere': undefined
  'tailscale.managedElsewhere': undefined
  'tailscale.needsApproval': undefined
  'tailscale.needsLogin': undefined
  'tailscale.netcheckElsewhere': undefined
  'tailscale.noPackageManager': undefined
  'tailscale.noReply': undefined
  'tailscale.noReport': undefined
  'tailscale.noService': { name: string | number }
  'tailscale.noSpace': { path: string | number; free: string | number; need: string | number }
  'tailscale.node': undefined
  'tailscale.nodeName': undefined
  'tailscale.notConfigured': undefined
  'tailscale.notInstalled': undefined
  'tailscale.notReady': undefined
  'tailscale.notRunning': undefined
  'tailscale.official': undefined
  'tailscale.offline': undefined
  'tailscale.openLink': undefined
  'tailscale.otherUser': undefined
  'tailscale.overview': undefined
  'tailscale.owner': undefined
  'tailscale.peers': undefined
  'tailscale.portMapping': undefined
  'tailscale.publicAddress': undefined
  'tailscale.qrCode': undefined
  'tailscale.reset': undefined
  'tailscale.resetText': undefined
  'tailscale.run': undefined
  'tailscale.runAgain': undefined
  'tailscale.running': undefined
  'tailscale.seeLog': undefined
  'tailscale.serviceFailed': undefined
  'tailscale.source': undefined
  'tailscale.space': { need: string | number; free: string | number }
  'tailscale.startFailed': undefined
  'tailscale.starting': undefined
  'tailscale.stopFirst': undefined
  'tailscale.stopped': undefined
  'tailscale.storage': undefined
  'tailscale.switch': undefined
  'tailscale.switchText': undefined
  'tailscale.tagRequired': undefined
  'tailscale.tags': undefined
  'tailscale.timeout': undefined
  'tailscale.took': undefined
  'tailscale.udpPort': undefined
  'time.daysHours': { days: string | number; hours: string | number }
  'time.hoursMinutes': { hours: string | number; minutes: string | number }
  'time.minutes': { count: string | number }
  'time.seconds': { count: string | number }
  'traffic.badHex': undefined
  'traffic.breaks': { count: string | number }
  'traffic.clear': undefined
  'traffic.copyPrefix': undefined
  'traffic.direction': undefined
  'traffic.disconnected': undefined
  'traffic.ending': undefined
  'traffic.format': undefined
  'traffic.interrupted': undefined
  'traffic.missed': undefined
  'traffic.missedBytes': { count: string | number }
  'traffic.missedUnknown': undefined
  'traffic.mode': undefined
  'traffic.monitor': undefined
  'traffic.monitorOnly': undefined
  'traffic.noEnding': undefined
  'traffic.noUser': undefined
  'traffic.noWrap': undefined
  'traffic.pause': undefined
  'traffic.readOnly': undefined
  'traffic.send': undefined
  'traffic.sendTo': undefined
  'traffic.terminal': undefined
  'traffic.text': undefined
  'traffic.textOnly': undefined
  'traffic.timestamp': undefined
  'traffic.toSerial': undefined
  'traffic.toUser': undefined
  'traffic.view': undefined
  'traffic.wrap': undefined
  'traffic.wrapAfter': { ms: string | number }
  'traffic.write': undefined
  'tray.browser': undefined
  'tray.dataDir': undefined
  'tray.loading': undefined
  'tray.noResponse': undefined
  'tray.noWebView': undefined
  'tray.open': undefined
  'tray.quit': undefined
  'tray.quitTip': undefined
  'tray.status': { used: string | number; total: string | number }
  'ui.add': undefined
  'ui.address': undefined
  'ui.all': undefined
  'ui.auto': undefined
  'ui.available': undefined
  'ui.cancel': undefined
  'ui.change': undefined
  'ui.clear': undefined
  'ui.close': undefined
  'ui.copied': undefined
  'ui.copy': undefined
  'ui.create': undefined
  'ui.default': undefined
  'ui.delete': undefined
  'ui.done': undefined
  'ui.download': undefined
  'ui.duration': undefined
  'ui.enabled': undefined
  'ui.failed': undefined
  'ui.install': undefined
  'ui.installed': undefined
  'ui.latency': undefined
  'ui.location': undefined
  'ui.menu': undefined
  'ui.name': undefined
  'ui.never': undefined
  'ui.no': undefined
  'ui.noChanges': undefined
  'ui.none': undefined
  'ui.notEnabled': undefined
  'ui.notInstalled': undefined
  'ui.notSet': undefined
  'ui.off': undefined
  'ui.offline': undefined
  'ui.online': undefined
  'ui.optional': undefined
  'ui.port': undefined
  'ui.ports': undefined
  'ui.refresh': undefined
  'ui.remove': undefined
  'ui.result': undefined
  'ui.revert': undefined
  'ui.running': undefined
  'ui.save': undefined
  'ui.saved': undefined
  'ui.set': undefined
  'ui.setUp': undefined
  'ui.size': undefined
  'ui.start': undefined
  'ui.state': undefined
  'ui.stop': undefined
  'ui.stopped': undefined
  'ui.system': undefined
  'ui.test': undefined
  'ui.time': undefined
  'ui.unavailable': undefined
  'ui.uninstall': undefined
  'ui.version': undefined
  'ui.view': undefined
  'ui.yes': undefined
  'update.alreadyDownloaded': undefined
  'update.auto': undefined
  'update.available': { version: string | number }
  'update.badFile': undefined
  'update.badManifest': undefined
  'update.badUrl': { value: string | number }
  'update.canceled': undefined
  'update.check': undefined
  'update.checkFailed': undefined
  'update.checkFirst': undefined
  'update.checking': undefined
  'update.command': undefined
  'update.confirming': undefined
  'update.current': undefined
  'update.discard': undefined
  'update.downloadFailed': undefined
  'update.downloading': undefined
  'update.inProgress': undefined
  'update.install': { version: string | number }
  'update.installAction': undefined
  'update.installFailed': undefined
  'update.lastCheck': undefined
  'update.latest': undefined
  'update.manifest': undefined
  'update.needsPerson': undefined
  'update.noAddress': undefined
  'update.noBuild': { platform: string | number }
  'update.noTrial': undefined
  'update.notBack': undefined
  'update.notChecked': undefined
  'update.notDownloaded': undefined
  'update.notPackage': undefined
  'update.notes': undefined
  'update.preparing': undefined
  'update.receiving': { percent: string | number }
  'update.remotePackageText': { name: string | number }
  'update.remoteText': { name: string | number }
  'update.remoteTo': { version: string | number }
  'update.replaceFailed': { file: string | number }
  'update.replacing': undefined
  'update.restartFailed': undefined
  'update.restarting': undefined
  'update.rolledBack': { version: string | number }
  'update.sending': { percent: string | number }
  'update.tooOld': undefined
  'update.unsupported': undefined
  'update.upToDate': undefined
  'update.update': undefined
  'update.updating': { version: string | number }
  'usb.addTitle': undefined
  'usb.attachFailed': undefined
  'usb.connected': undefined
  'usb.delete': undefined
  'usb.deleteText': { name: string | number }
  'usb.device': undefined
  'usb.disconnected': undefined
  'usb.duplicate': { name: string | number }
  'usb.interrupts': undefined
  'usb.needsRoot': undefined
  'usb.noModule': { name: string | number }
  'usb.noShareTool': undefined
  'usb.notAllowed': undefined
  'usb.notFound': undefined
  'usb.notPlugged': undefined
  'usb.removeToolText': undefined
  'usb.serialNumber': undefined
  'usb.shareTool': undefined
  'usb.shareToolText': undefined
  'usb.takeOverFailed': undefined
  'usb.tooMany': { count: string | number }
  'usb.unavailable': undefined
  'usb.unsupported': undefined
  'virtual.attachFailed': undefined
  'virtual.badInstaller': undefined
  'virtual.browserDownload': undefined
  'virtual.creating': undefined
  'virtual.device': undefined
  'virtual.driver': undefined
  'virtual.installApp': undefined
  'virtual.installFailed': undefined
  'virtual.installText': undefined
  'virtual.installing': undefined
  'virtual.noDriver': undefined
  'virtual.noPort': undefined
  'virtual.removeApp': undefined
  'virtual.removeText': undefined
  'virtual.removed': undefined
  'virtual.serial': undefined
  'virtual.unsupported': undefined
}
