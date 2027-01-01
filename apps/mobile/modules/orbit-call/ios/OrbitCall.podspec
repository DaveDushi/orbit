require 'json'

# Siri (plugins/with-siri.js) writes "orbit.siri" into Podfile.properties.json: only then OrbitSiri.swift compiles its
# Intents code (condition ORBIT_SIRI). Without the key (ORBIT_SIRI=off, or no prebuild) the module has no Siri.
podfile_properties = JSON.parse(File.read(File.join(Pod::Config.instance.installation_root.to_s, 'Podfile.properties.json'))) rescue {}
siri = podfile_properties['orbit.siri'] == 'true'

Pod::Spec.new do |s|
  s.name           = 'OrbitCall'
  s.version        = '1.0.0'
  s.summary        = 'A huddle ring as a phone call: PushKit VoIP pushes and CallKit'
  s.description    = 'Orbit (apps/mobile/modules/orbit-call): reports each VoIP push to CallKit at once.'
  s.author         = ''
  s.homepage       = 'https://github.com/DaveDushi/orbit'
  s.license        = 'MIT'
  s.platforms      = { :ios => '16.4' }
  s.source         = { git: '' }
  s.static_framework = true
  s.swift_version  = '5.9'

  s.dependency 'ExpoModulesCore'
  s.frameworks = ['AVFoundation', 'AVKit', 'CallKit', 'PushKit', 'StoreKit', 'UIKit'] + (siri ? ['Intents'] : [])

  s.pod_target_xcconfig = {
    'DEFINES_MODULE' => 'YES'
  }.merge(siri ? { 'SWIFT_ACTIVE_COMPILATION_CONDITIONS' => '$(inherited) ORBIT_SIRI' } : {})

  s.source_files = "**/*.{h,m,swift}"
end
