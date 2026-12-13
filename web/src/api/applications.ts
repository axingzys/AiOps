import request from '@/utils/request'
import type { ResourceRef } from './resourceExplorer'

export type ApplicationVisibility = 'shared' | 'private'
export interface ApplicationInput { name: string; description: string; owner: string; environment: string; businessSystem: string; visibility?: ApplicationVisibility }
export interface Application extends ApplicationInput { id: string; visibility?: ApplicationVisibility; bindingCount?: number; canManage?: boolean; createdByMe?: boolean; createdAt: string; updatedAt: string }
export interface ExternalAssetRef { kind: 'host' | 'database'; id: number; identity: string }
export type BindingInput = { kind: 'kubernetes'; resourceRef: ResourceRef } | { kind: 'external'; externalRef: ExternalAssetRef }
export interface ApplicationBinding { bindingId: string; kind: string; status: 'ready' | 'forbidden' | 'missing' | 'stale' | 'unavailable'; resourceRef?: ResourceRef; externalRef?: ExternalAssetRef; displayName?: string; verifiedAt?: string }
export type NoteCategory = 'fact' | 'assessment' | 'action' | 'verification'
export interface ApplicationNote { id: string; category: NoteCategory; text: string; authorName?: string; canDelete?: boolean; createdAt: string }
export interface EvidenceLink { path: string; query: Record<string, string> }
export interface EvidenceItem { id: string; source: string; bindingId: string; kind: string; title: string; status: string; severity: string; eventTime: string | null; receivedAt: string | null; collectedAt: string; timeBasis: string; sourceRef?: ResourceRef; link?: EvidenceLink }
export interface EvidenceSource { source: string; bindingId: string; status: 'available' | 'empty' | 'forbidden' | 'unavailable' | 'linked'; items: EvidenceItem[]; link?: EvidenceLink; collectedAt: string; truncated: boolean; warningCode?: string }
export interface EvidenceWindow { from: string; to: string }
export interface ApplicationTimeline { contextId: string; window: EvidenceWindow; bindings: ApplicationBinding[]; sources: EvidenceSource[]; items: EvidenceItem[]; notes: ApplicationNote[]; notesAreUserStatements: boolean; notesTruncated: boolean; collectedAt: string; partial?: boolean }

const base = '/api/v1/plugins/kubernetes/applications'
const path = (id: string) => `${base}/${encodeURIComponent(id)}`
export const listApplications = () => request<{ items: Application[]; truncated: boolean }>({ url: base, method: 'get', skipErrorMessage: true })
export const createApplication = (data: ApplicationInput) => request<Application>({ url: base, method: 'post', data, skipErrorMessage: true })
export const updateApplication = (id: string, data: ApplicationInput) => request<Application>({ url: path(id), method: 'put', data, skipErrorMessage: true })
export const deleteApplication = (id: string) => request<void>({ url: path(id), method: 'delete', skipErrorMessage: true })
export const listApplicationBindings = (id: string) => request<{ items: ApplicationBinding[] }>({ url: `${path(id)}/bindings`, method: 'get', skipErrorMessage: true })
export const previewApplicationBinding = (id: string, data: BindingInput) => request<ApplicationBinding>({ url: `${path(id)}/bindings/preview`, method: 'post', data, skipErrorMessage: true })
export const createApplicationBinding = (id: string, data: BindingInput) => request<ApplicationBinding>({ url: `${path(id)}/bindings`, method: 'post', data, skipErrorMessage: true })
export const deleteApplicationBinding = (id: string, bindingId: string) => request<void>({ url: `${path(id)}/bindings/${encodeURIComponent(bindingId)}`, method: 'delete', skipErrorMessage: true })
export const getApplicationTimeline = (id: string, window: EvidenceWindow) => request<ApplicationTimeline>({ url: `${path(id)}/timeline`, method: 'get', params: window, skipErrorMessage: true })
export const listApplicationNotes = (id: string) => request<{ items: ApplicationNote[]; truncated: boolean; notesAreUserStatements: boolean }>({ url: `${path(id)}/notes`, method: 'get', skipErrorMessage: true })
export const createApplicationNote = (id: string, category: NoteCategory, text: string) => request<ApplicationNote>({ url: `${path(id)}/notes`, method: 'post', data: { category, text }, skipErrorMessage: true })
export const deleteApplicationNote = (id: string, noteId: string) => request<void>({ url: `${path(id)}/notes/${encodeURIComponent(noteId)}`, method: 'delete', skipErrorMessage: true })
