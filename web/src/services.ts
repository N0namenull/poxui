import type { Group } from './types'

// Starter lists become editable rules, not a remote feed or a new config format.
// Telegram clients also dial IPv4 addresses from https://core.telegram.org/resources/cidr.txt.
export const services = {
  YouTube: ['youtube.com', 'youtu.be', 'youtube-nocookie.com', 'googlevideo.com', 'ytimg.com',
    'youtubei.googleapis.com', 'youtube.googleapis.com', 'youtubeeducation.com', 'yt.be', 'yt3.ggpht.com'],
  Telegram: ['t.me', 'telegram.org', 'telegram.me', 'telegram.dog', 'telegra.ph', 'telesco.pe', 'tcdn.me',
    '91.108.56.0/22', '91.108.4.0/22', '91.108.8.0/22', '91.108.16.0/22', '91.108.12.0/22',
    '149.154.160.0/20', '91.105.192.0/23', '91.108.20.0/22', '185.76.151.0/24'],
  AI: ['chatgpt.com', 'openai.com', 'oaistatic.com', 'oaiusercontent.com', 'claude.ai', 'claude.com',
    'anthropic.com', 'claudeusercontent.com', 'gemini.google.com', 'aistudio.google.com',
    'generativelanguage.googleapis.com', 'deepseek.com', 'perplexity.ai', 'grok.com', 'x.ai', 'mistral.ai'],
  Discord: ['discord.com', 'discord.gg', 'discordapp.com', 'discordapp.net', 'discord.media', 'discordcdn.com'],
  Instagram: ['instagram.com', 'cdninstagram.com', 'ig.me'],
  Netflix: ['netflix.com', 'netflix.net', 'nflxext.com', 'nflximg.com', 'nflximg.net', 'nflxso.net', 'nflxvideo.net'],
} as const

export type Service = keyof typeof services
export const serviceNames = Object.keys(services) as Service[]

// Do not overwrite or duplicate an existing group, including one the user disabled.
export function serviceGroup(groups: Group[], id: Service): Group | undefined {
  return groups.find(group => services[id].every(entry => group.entries.includes(entry)))
}

export function addServices(groups: Group[], ids: Service[], target: string, label: (id: Service) => string): boolean {
  const pending = ids.filter(id => !serviceGroup(groups, id))
  if (!pending.length || groups.length + pending.length > 16) return false
  for (const id of pending) groups.push({ name: label(id), target, entries: [...services[id]] })
  return true
}
