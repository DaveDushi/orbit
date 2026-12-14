import { expect, test } from 'bun:test'
import { grantSitesFromText } from '@orbit/api/agentBrowser'

test('the sites of a routine grant: hosts from lines, commas and pasted addresses, once each', () => {
  expect(grantSitesFromText('https://SellerCentral.amazon.com/business-reports?x=1\nseller-us.tiktok.com, www.etm.example\n\nsellercentral.amazon.com')).toEqual([
    'sellercentral.amazon.com',
    'seller-us.tiktok.com',
    'etm.example',
  ])
  expect(grantSitesFromText('  \n , ')).toEqual([])
})
