/**
 * Siri and message notifications on the iPhone (`.ai/carplay.md`): two app extensions and the app's Siri settings.
 *
 * - OrbitIntents (Intents extension): send a message, read and mark messages, start a call.
 * - OrbitNotificationService (Notification Service Extension): a chat push shows as a message from its sender.
 * - The app: the Siri and Communication Notifications entitlements, the Siri usage text, and the intents it donates.
 *
 * The extensions share the app group of the share extension (expo-sharing): the app saves the accounts in a keychain
 * item of that group. Sources are in `targets/`; prebuild copies them into `ios/<target>/`. EAS signs the targets
 * through `extra.eas.build.experimental.ios.appExtensions`.
 */
const { withDangerousMod, withEntitlementsPlist, withInfoPlist, withPodfileProperties, withXcodeProject } = require('expo/config-plugins')
const plist = require('@expo/plist').default
const fs = require('fs')
const path = require('path')

const APP_GROUP = 'group.com.easytomanage.orbit'
const DEPLOYMENT_TARGET = '16.4'
const EMBED_PHASE = 'Embed Orbit Extensions'
const SOURCES = path.join(__dirname, '..', 'targets')

const TARGETS = [
  {
    name: 'OrbitIntents',
    suffix: 'intents',
    displayName: 'Orbit Siri',
    sources: ['IntentHandler.swift'],
    extension: {
      NSExtensionAttributes: {
        IntentsSupported: ['INSendMessageIntent', 'INSearchForMessagesIntent', 'INSetMessageAttributeIntent', 'INStartCallIntent'],
        // Also while the phone is locked, as in the car: the extension acts only through the server's checks.
        IntentsRestrictedWhileLocked: [],
      },
      NSExtensionPointIdentifier: 'com.apple.intents-service',
      NSExtensionPrincipalClass: '$(PRODUCT_MODULE_NAME).IntentHandler',
    },
  },
  {
    name: 'OrbitNotificationService',
    suffix: 'notification-service',
    displayName: 'Orbit Notifications',
    sources: ['NotificationService.swift'],
    extension: {
      NSExtensionAttributes: { IntentsSupported: ['INSendMessageIntent'] },
      NSExtensionPointIdentifier: 'com.apple.usernotifications.service',
      NSExtensionPrincipalClass: '$(PRODUCT_MODULE_NAME).NotificationService',
    },
  },
]

const entitlements = { 'com.apple.security.application-groups': [APP_GROUP] }

/** The files of a target in `ios/<name>/`; each name is unique in the project (the share extension has an Info.plist). */
const filesOf = (target) => ({
  sources: [...target.sources, `${target.name}Shared.swift`],
  infoPlist: `${target.name}-Info.plist`,
  entitlements: `${target.name}.entitlements`,
})

function withAppSettings(config) {
  config = withEntitlementsPlist(config, (config) => {
    config.modResults['com.apple.developer.siri'] = true
    config.modResults['com.apple.developer.usernotifications.communication'] = true
    return config
  })
  return withInfoPlist(config, (config) => {
    config.modResults.NSSiriUsageDescription = 'Siri sends and reads your Orbit messages and calls people in Orbit when you ask, also in the car.'
    const types = new Set(config.modResults.NSUserActivityTypes ?? [])
    for (const type of ['INSendMessageIntent', 'INStartCallIntent']) types.add(type)
    config.modResults.NSUserActivityTypes = [...types]
    return config
  })
}

function withEasExtensions(config, bundleId) {
  const ios = config.extra?.eas?.build?.experimental?.ios ?? {}
  const list = (ios.appExtensions ?? []).filter((item) => !TARGETS.some((target) => target.name === item.targetName))
  for (const target of TARGETS) list.push({ targetName: target.name, bundleIdentifier: `${bundleId}.${target.suffix}`, entitlements })
  config.extra = {
    ...config.extra,
    eas: { ...config.extra?.eas, build: { ...config.extra?.eas?.build, experimental: { ...config.extra?.eas?.build?.experimental, ios: { ...ios, appExtensions: list } } } },
  }
  return config
}

function withFiles(config) {
  return withDangerousMod(config, [
    'ios',
    (config) => {
      for (const target of TARGETS) {
        const dir = path.join(config.modRequest.platformProjectRoot, target.name)
        const files = filesOf(target)
        fs.mkdirSync(dir, { recursive: true })
        for (const source of target.sources) fs.copyFileSync(path.join(SOURCES, target.name, source), path.join(dir, source))
        fs.copyFileSync(path.join(SOURCES, 'shared', 'OrbitShared.swift'), path.join(dir, files.sources[files.sources.length - 1]))
        fs.writeFileSync(path.join(dir, files.entitlements), plist.build(entitlements))
        fs.writeFileSync(
          path.join(dir, files.infoPlist),
          plist.build({
            CFBundleDevelopmentRegion: '$(DEVELOPMENT_LANGUAGE)',
            CFBundleDisplayName: target.displayName,
            CFBundleExecutable: '$(EXECUTABLE_NAME)',
            CFBundleIdentifier: '$(PRODUCT_BUNDLE_IDENTIFIER)',
            CFBundleInfoDictionaryVersion: '6.0',
            CFBundleName: '$(PRODUCT_NAME)',
            CFBundlePackageType: 'XPC!',
            CFBundleShortVersionString: '$(MARKETING_VERSION)',
            CFBundleVersion: '$(CURRENT_PROJECT_VERSION)',
            NSExtension: target.extension,
          }),
        )
      }
      return config
    },
  ])
}

function buildSettings(target, bundleId, config) {
  const files = filesOf(target)
  const common = {
    CLANG_ENABLE_MODULES: 'YES',
    CODE_SIGN_ENTITLEMENTS: `"${target.name}/${files.entitlements}"`,
    CODE_SIGN_STYLE: 'Automatic',
    CURRENT_PROJECT_VERSION: `"${config.ios?.buildNumber ?? '1'}"`,
    GENERATE_INFOPLIST_FILE: 'NO',
    INFOPLIST_FILE: `"${target.name}/${files.infoPlist}"`,
    IPHONEOS_DEPLOYMENT_TARGET: `"${DEPLOYMENT_TARGET}"`,
    LD_RUNPATH_SEARCH_PATHS: ['"$(inherited)"', '"@executable_path/Frameworks"', '"@executable_path/../../Frameworks"'],
    MARKETING_VERSION: config.version ?? '1.0',
    PRODUCT_BUNDLE_IDENTIFIER: `"${bundleId}.${target.suffix}"`,
    PRODUCT_NAME: '"$(TARGET_NAME)"',
    SKIP_INSTALL: 'YES',
    SWIFT_VERSION: '5.0',
    TARGETED_DEVICE_FAMILY: '"1,2"',
  }
  return [
    { name: 'Debug', isa: 'XCBuildConfiguration', buildSettings: { ...common, DEBUG_INFORMATION_FORMAT: 'dwarf', SWIFT_OPTIMIZATION_LEVEL: '"-Onone"', SWIFT_ACTIVE_COMPILATION_CONDITIONS: '"DEBUG $(inherited)"' } },
    { name: 'Release', isa: 'XCBuildConfiguration', buildSettings: { ...common, DEBUG_INFORMATION_FORMAT: '"dwarf-with-dsym"', SWIFT_COMPILATION_MODE: 'wholemodule', COPY_PHASE_STRIP: 'NO' } },
  ]
}

function withTargets(config, bundleId) {
  return withXcodeProject(config, (config) => {
    const project = config.modResults
    const objects = project.hash.project.objects
    objects.PBXTargetDependency ??= {}
    objects.PBXContainerItemProxy ??= {}
    const app = project.getFirstTarget()
    for (const target of TARGETS) {
      // prebuild without --clean: the target is there already
      if (project.pbxTargetByName(target.name)) continue
      const files = filesOf(target)
      const uuid = project.generateUuid()
      const configurations = project.addXCConfigurationList(buildSettings(target, bundleId, config), 'Release', `Build configuration list for PBXNativeTarget "${target.name}"`)
      const product = project.addProductFile(target.name, {
        basename: `${target.name}.appex`,
        group: EMBED_PHASE,
        explicitFileType: 'wrapper.app-extension',
        settings: { ATTRIBUTES: ['RemoveHeadersOnCopy'] },
        includeInIndex: 0,
        path: `${target.name}.appex`,
        sourceTree: 'BUILT_PRODUCTS_DIR',
      })
      const native = {
        uuid,
        pbxNativeTarget: {
          isa: 'PBXNativeTarget',
          name: target.name,
          productName: target.name,
          productReference: product.fileRef,
          productType: '"com.apple.product-type.app-extension"',
          buildConfigurationList: configurations.uuid,
          buildPhases: [],
          buildRules: [],
          dependencies: [],
        },
      }
      project.addToPbxNativeTargetSection(native)
      project.addToPbxProjectSection(native)
      const attributes = project.pbxProjectSection()[project.getFirstProject().uuid].attributes
      attributes.TargetAttributes ??= {}
      attributes.TargetAttributes[uuid] = { CreatedOnToolsVersion: '15.1', LastSwiftMigration: 1250, ProvisioningStyle: 'Automatic' }
      project.addBuildPhase(files.sources, 'PBXSourcesBuildPhase', target.name, uuid, 'app_extension', '""')
      project.addBuildPhase([], 'PBXFrameworksBuildPhase', target.name, uuid, 'app_extension', '""')
      project.addBuildPhase([], 'PBXResourcesBuildPhase', target.name, uuid, 'app_extension', '""')

      // the app embeds the extension (one copy phase for Orbit's extensions) and builds it first
      if (!project.buildPhaseObject('PBXCopyFilesBuildPhase', EMBED_PHASE, app.uuid)) {
        project.addBuildPhase([], 'PBXCopyFilesBuildPhase', EMBED_PHASE, app.uuid, 'app_extension', '""')
      }
      project.buildPhaseObject('PBXCopyFilesBuildPhase', EMBED_PHASE, app.uuid).files.push({ value: product.uuid, comment: `${product.basename} in ${EMBED_PHASE}` })
      project.addToPbxBuildFileSection(product)
      project.addTargetDependency(app.uuid, [uuid])

      const group = project.addPbxGroup([...files.sources, files.infoPlist, files.entitlements], target.name, target.name)
      project.addToPbxGroup(group.uuid, project.getFirstProject().firstProject.mainGroup)
    }
    return config
  })
}

module.exports = function withSiri(config) {
  // A build before the Apple portal has the Siri capabilities (.ai/carplay.md) leaves Siri out: ORBIT_SIRI=off in the
  // build's env (eas.json). The call module's podspec reads "orbit.siri": only "true" compiles OrbitSiri.swift's Intents
  // code, so a build without Siri compiles none of it.
  const on = process.env.ORBIT_SIRI !== 'off'
  config = withPodfileProperties(config, (config) => {
    config.modResults['orbit.siri'] = String(on)
    return config
  })
  if (!on) return config
  const bundleId = config.ios?.bundleIdentifier
  if (!bundleId) throw new Error('with-siri: ios.bundleIdentifier is missing')
  config = withAppSettings(config)
  config = withEasExtensions(config, bundleId)
  config = withFiles(config)
  return withTargets(config, bundleId)
}
