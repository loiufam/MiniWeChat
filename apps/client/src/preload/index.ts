import { contextBridge } from 'electron'

contextBridge.exposeInMainWorld('miniwechat', {
  platform: process.platform,
})
