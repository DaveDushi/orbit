import { describe, expect, test } from 'bun:test'
import { selectionOf, toggleSection, withSelection } from './selection'

const tasks = ['list_tasks', 'create_task', 'update_task']
const docs = ['read_page', 'write_page']
const all = [...tasks, ...docs]

describe('selectionOf', () => {
  test('is all, some or none of a section, whatever is ticked elsewhere', () => {
    expect(selectionOf([...tasks, 'read_page'], tasks)).toBe('all')
    expect(selectionOf(['create_task', 'read_page'], tasks)).toBe('some')
    expect(selectionOf(['read_page'], tasks)).toBe('none')
  })

  test('an empty section is none', () => {
    expect(selectionOf(['create_task'], [])).toBe('none')
  })
})

describe('withSelection', () => {
  test('select all and clear all of the whole list', () => {
    expect(withSelection(['create_task'], all, true)).toEqual(all)
    expect(withSelection(['create_task', 'read_page'], all, false)).toEqual([])
  })

  test('changes only its items and keeps the other ticks once each', () => {
    expect(withSelection(['read_page', 'create_task'], tasks, true)).toEqual(['read_page', ...tasks])
    expect(withSelection(['read_page', 'create_task'], tasks, false)).toEqual(['read_page'])
  })

  test('keeps ticks the list does not show (a tool Orbit dropped from the catalog)', () => {
    expect(withSelection(['old_tool'], all, false)).toEqual(['old_tool'])
  })
})

describe('toggleSection', () => {
  test('unchecked and mixed sections get all ticked; a checked one is cleared', () => {
    expect(toggleSection(['read_page'], tasks)).toEqual(['read_page', ...tasks])
    expect(toggleSection(['update_task', 'read_page'], tasks)).toEqual(['read_page', ...tasks])
    expect(toggleSection([...tasks, 'read_page'], tasks)).toEqual(['read_page'])
  })

  test('two clicks from mixed end with none ticked, so the section never stays mixed', () => {
    const once = toggleSection(['create_task'], tasks)
    expect(selectionOf(once, tasks)).toBe('all')
    expect(selectionOf(toggleSection(once, tasks), tasks)).toBe('none')
  })
})
