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
  s.frameworks = 'AVFoundation', 'AVKit', 'CallKit', 'Intents', 'PushKit', 'StoreKit', 'UIKit'

  s.pod_target_xcconfig = {
    'DEFINES_MODULE' => 'YES'
  }

  s.source_files = "**/*.{h,m,swift}"
end
